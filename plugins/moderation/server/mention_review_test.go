package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type reviewTestAPI struct {
	*mentionTestAPI
	values      map[string][]byte
	session     *model.Session
	denyPosting bool
	failNotice  bool
}

func (a *reviewTestAPI) GetPluginID() string { return "se.test.plugin" }
func (a *reviewTestAPI) HasPermissionToChannel(userID, channelID string, permission *model.Permission) bool {
	if a.denyPosting && permission.Id == model.PermissionCreatePost.Id {
		return false
	}
	return a.mentionTestAPI.HasPermissionToChannel(userID, channelID, permission)
}
func (a *reviewTestAPI) GetSession(string) (*model.Session, *model.AppError) {
	return a.session, nil
}
func (a *reviewTestAPI) SendEphemeralPost(userID string, post *model.Post) *model.Post {
	if a.failNotice {
		return nil
	}
	return a.mentionTestAPI.SendEphemeralPost(userID, post)
}
func (a *reviewTestAPI) KVSetWithExpiry(key string, value []byte, _ int64) *model.AppError {
	a.values[key] = bytes.Clone(value)
	return nil
}
func (a *reviewTestAPI) KVSet(key string, value []byte) *model.AppError {
	a.values[key] = bytes.Clone(value)
	return nil
}
func (a *reviewTestAPI) KVGet(key string) ([]byte, *model.AppError) {
	return bytes.Clone(a.values[key]), nil
}
func (a *reviewTestAPI) KVDelete(key string) *model.AppError {
	delete(a.values, key)
	return nil
}
func (a *reviewTestAPI) KVCompareAndDelete(key string, value []byte) (bool, *model.AppError) {
	if !bytes.Equal(a.values[key], value) {
		return false, nil
	}
	delete(a.values, key)
	return true, nil
}
func (a *reviewTestAPI) GetEmojiByName(name string) (*model.Emoji, *model.AppError) {
	return &model.Emoji{Name: name}, nil
}
func TestMentionReviewLocksWithoutStoringOrPostingMessage(t *testing.T) {
	api := &reviewTestAPI{mentionTestAPI: newMentionAPI(model.ChannelTypePrivate, 31), values: map[string][]byte{}}
	config := &configuration{MentionLimits_OnOffBool: true, ThreadLockingEnabled: true, AtChannel_OnOffBool: true}
	p := newMentionPlugin(api.mentionTestAPI, config)
	p.SetAPI(api)
	p.threadBot = model.Bot{UserId: model.NewId()}
	post := mentionPost(model.NewId(), "@channel private body")
	post.FileIds = []string{model.NewId()}
	post.RootId = mentionRootID
	api.session = &model.Session{UserId: post.UserId}
	if _, reason := p.MessageWillBePosted(&plugin.Context{SessionId: model.NewId()}, post); reason == "" {
		t.Fatal("original message must be rejected for review")
	}
	var reviewID string
	for key, value := range api.values {
		if strings.Contains(key, post.Message) || strings.Contains(string(value), post.Message) || strings.Contains(string(value), post.FileIds[0]) {
			t.Fatal("review must not store message content or attachments")
		}
		reviewID = strings.TrimPrefix(key, mentionReviewPrefix)
	}
	if len(api.ephemeral) != 1 {
		t.Fatal("expected an ephemeral review")
	}
	notification := api.ephemeral[0]
	expected := "Channel-wide mentions can cause members to follow the thread and receive notifications for all replies. For that reason, you must lock this thread to only `@channel` messages to be able to send your message.\n\n" +
		"Do you want to lock this thread so only `@channel` replies are allowed?\n\n" +
		"After locking, click **Retry** to send your message.\n\n" +
		"Alternatively, use `/at-channel <message>` in this thread to post your message in the current channel with a link to this thread."
	if notification.Message != expected {
		t.Fatalf("unexpected long review: %q", notification.Message)
	}
	attachments, ok := notification.GetProp(model.PostPropsAttachments).([]*model.MessageAttachment)
	if !ok || len(attachments) != 1 || len(attachments[0].Actions) != 3 {
		t.Fatal("review must offer lock, cancel, and lock and shorten actions")
	}
	for i, expected := range []struct{ label, action string }{
		{"Lock thread", "lock"},
		{"Don't lock", "cancel"},
		{"Lock & shorten warning next time", "lock_short"},
	} {
		got := attachments[0].Actions[i]
		if got.Name != expected.label || got.Integration.Context["action"] != expected.action {
			t.Errorf("action %d: got %q (%v), want %q (%s)", i, got.Name, got.Integration.Context["action"], expected.label, expected.action)
		}
	}
	action := model.PostActionIntegrationRequest{
		UserId: post.UserId, ChannelId: post.ChannelId, TeamId: mentionTeamID,
		Context: map[string]any{"review_id": reviewID, "action": "lock_short"},
	}
	send := func(path, user string, body any) *httptest.ResponseRecorder {
		t.Helper()
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(data))
		r.Header.Set("Mattermost-User-Id", user)
		w := httptest.NewRecorder()
		p.ServeHTTP(nil, w, r)
		return w
	}
	if w := send(mentionReviewPath, "other", action); w.Code != http.StatusForbidden {
		t.Fatalf("another user acted on review: %d", w.Code)
	}
	if w := send(mentionReviewPath, post.UserId, action); w.Code != http.StatusOK || strings.Contains(w.Body.String(), "Retry") {
		t.Fatalf("lock action failed or returned a duplicate notice: %d %s", w.Code, w.Body.String())
	}
	if len(api.ephemeral) != 2 || api.ephemeral[1].UserId != p.threadBot.UserId ||
		api.ephemeral[1].ChannelId != post.ChannelId || api.ephemeral[1].RootId != post.RootId ||
		!strings.Contains(api.ephemeral[1].Message, "Retry") {
		t.Fatalf("lock confirmation must come from the thread bot in the same thread: %+v", api.ephemeral)
	}
	if len(api.created) != 0 || len(api.reactions) != 1 || api.reactions[0].EmojiName != threadMentionLockedEmoji {
		t.Fatalf("confirmation must only lock: posts=%v reactions=%v", api.created, api.reactions)
	}
	if d := p.evaluateThresholdMentions(post, config); d.Action != mentionAllow {
		t.Fatalf("locked thread should allow retry: %+v", d)
	}
	if result, reason := p.MessageWillBePosted(&plugin.Context{SessionId: model.NewId()}, post); result == nil || reason != "" {
		t.Fatalf("locked thread rejected retry: %q", reason)
	}
	if w := send(mentionReviewPath, post.UserId, action); w.Code != http.StatusConflict {
		t.Fatalf("confirmation replay accepted: %d", w.Code)
	}
	if len(api.values[mentionShortPrefix+post.UserId]) == 0 {
		t.Fatal("short warning preference was not saved")
	}
	api.reactions = nil
	if err := p.sendMentionReview(post, p.evaluateThresholdMentions(post, config)); err != nil {
		t.Fatal(err)
	}
	next := api.ephemeral[len(api.ephemeral)-1]
	if next.Message != "Do you want to lock this thread so only `@channel` replies are allowed?\n\nAfter locking, click **Retry** to send your message." {
		t.Fatalf("unexpected short review: %q", next.Message)
	}
	nextAttachments, ok := next.GetProp(model.PostPropsAttachments).([]*model.MessageAttachment)
	if !ok || len(nextAttachments) != 1 || len(nextAttachments[0].Actions) != 2 {
		t.Fatal("short warnings must offer only lock and cancel")
	}
	for i, expected := range []struct{ label, action string }{
		{"Lock thread", "lock"},
		{"Don't lock", "cancel"},
	} {
		got := nextAttachments[0].Actions[i]
		if got.Name != expected.label || got.Integration.Context["action"] != expected.action {
			t.Errorf("short warning action %d: got %q (%v), want %q (%s)", i, got.Name, got.Integration.Context["action"], expected.label, expected.action)
		}
	}
}

func TestMentionReviewUsesApplicableMention(t *testing.T) {
	for _, tc := range []struct {
		name, message, want string
	}{
		{"channel", "@channel", "@channel"},
		{"all", "@ALL", "@all"},
		{"here", "@here", "@here"},
		{"channel takes precedence", "@here @all @channel", "@channel"},
		{"all takes precedence", "@here @all", "@all"},
		{"ignore code and partial mentions", "`@channel` @channeling @all-hands @here", "@here"},
	} {
		for _, short := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/short=%t", tc.name, short), func(t *testing.T) {
				api := &reviewTestAPI{mentionTestAPI: newMentionAPI(model.ChannelTypePrivate, 31), values: map[string][]byte{}}
				p := newMentionPlugin(api.mentionTestAPI, &configuration{MentionLimits_OnOffBool: true})
				p.SetAPI(api)
				post := mentionPost(model.NewId(), tc.message)
				post.RootId = mentionRootID
				if short {
					api.values[mentionShortPrefix+post.UserId] = []byte("1")
				}
				if err := p.sendMentionReview(post, p.evaluateThresholdMentions(post, p.getConfiguration())); err != nil {
					t.Fatal(err)
				}
				message := api.ephemeral[0].Message
				question := "Do you want to lock this thread so only `" + tc.want + "` replies are allowed?"
				if !strings.Contains(message, question) || (!short && !strings.Contains(message, "only `"+tc.want+"` messages")) {
					t.Fatalf("incorrect mention in warning: %q", message)
				}
			})
		}
	}
}

func TestMentionReviewCancelDoesNotLock(t *testing.T) {
	api := &reviewTestAPI{mentionTestAPI: newMentionAPI(model.ChannelTypePrivate, 31), values: map[string][]byte{}}
	p := newMentionPlugin(api.mentionTestAPI, &configuration{MentionLimits_OnOffBool: true, ThreadLockingEnabled: true})
	p.SetAPI(api)
	p.threadBot = model.Bot{UserId: model.NewId()}
	post := mentionPost(model.NewId(), "@channel")
	post.RootId = mentionRootID
	if err := p.sendMentionReview(post, p.evaluateThresholdMentions(post, p.getConfiguration())); err != nil {
		t.Fatal(err)
	}
	var id string
	for key := range api.values {
		id = strings.TrimPrefix(key, mentionReviewPrefix)
	}
	action := model.PostActionIntegrationRequest{
		UserId: post.UserId, ChannelId: post.ChannelId, TeamId: mentionTeamID,
		Context: map[string]any{"review_id": id, "action": "cancel"},
	}
	data, _ := json.Marshal(action)
	r := httptest.NewRequest(http.MethodPost, mentionReviewPath, bytes.NewReader(data))
	r.Header.Set("Mattermost-User-Id", post.UserId)
	w := httptest.NewRecorder()
	p.ServeHTTP(nil, w, r)
	if w.Code != http.StatusOK || len(api.reactions) != 0 || len(api.created) != 0 || len(api.values) != 0 {
		t.Fatalf("cancel changed thread or post: status=%d reactions=%v", w.Code, api.reactions)
	}
}

func TestMentionReviewReportsFailedLockConfirmation(t *testing.T) {
	api := &reviewTestAPI{mentionTestAPI: newMentionAPI(model.ChannelTypePrivate, 31), values: map[string][]byte{}}
	p := newMentionPlugin(api.mentionTestAPI, &configuration{MentionLimits_OnOffBool: true, ThreadLockingEnabled: true})
	p.SetAPI(api)
	p.threadBot = model.Bot{UserId: model.NewId()}
	post := mentionPost(model.NewId(), "@channel")
	post.RootId = mentionRootID
	if err := p.sendMentionReview(post, p.evaluateThresholdMentions(post, p.getConfiguration())); err != nil {
		t.Fatal(err)
	}

	var id string
	for key := range api.values {
		id = strings.TrimPrefix(key, mentionReviewPrefix)
	}
	api.failNotice = true
	action := model.PostActionIntegrationRequest{
		UserId: post.UserId, ChannelId: post.ChannelId, TeamId: mentionTeamID,
		Context: map[string]any{"review_id": id, "action": "lock"},
	}
	data, _ := json.Marshal(action)
	r := httptest.NewRequest(http.MethodPost, mentionReviewPath, bytes.NewReader(data))
	r.Header.Set("Mattermost-User-Id", post.UserId)
	w := httptest.NewRecorder()
	p.ServeHTTP(nil, w, r)
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "check the thread") ||
		len(api.reactions) != 1 || api.logged == 0 {
		t.Fatalf("failed confirmation must report the locked thread's partial outcome: %d %q", w.Code, w.Body.String())
	}
}

func TestMentionReviewRemainsAvailableWhenLockFails(t *testing.T) {
	api := &reviewTestAPI{mentionTestAPI: newMentionAPI(model.ChannelTypePrivate, 31), values: map[string][]byte{}}
	api.failReaction = true
	p := newMentionPlugin(api.mentionTestAPI, &configuration{MentionLimits_OnOffBool: true, ThreadLockingEnabled: true})
	p.SetAPI(api)
	p.threadBot = model.Bot{UserId: model.NewId()}
	post := mentionPost(model.NewId(), "@channel")
	post.RootId = mentionRootID
	if err := p.sendMentionReview(post, p.evaluateThresholdMentions(post, p.getConfiguration())); err != nil {
		t.Fatal(err)
	}
	var id string
	for key := range api.values {
		id = strings.TrimPrefix(key, mentionReviewPrefix)
	}
	action := model.PostActionIntegrationRequest{
		UserId: post.UserId, ChannelId: post.ChannelId, TeamId: mentionTeamID,
		Context: map[string]any{"review_id": id, "action": "lock"},
	}
	data, _ := json.Marshal(action)
	r := httptest.NewRequest(http.MethodPost, mentionReviewPath, bytes.NewReader(data))
	r.Header.Set("Mattermost-User-Id", post.UserId)
	w := httptest.NewRecorder()
	p.ServeHTTP(nil, w, r)
	if w.Code != http.StatusConflict || len(api.values[mentionReviewPrefix+id]) == 0 {
		t.Fatalf("failed lock consumed review: status=%d body=%q", w.Code, w.Body.String())
	}
}

func TestMentionReviewRechecksPolicy(t *testing.T) {
	api := &reviewTestAPI{mentionTestAPI: newMentionAPI(model.ChannelTypePrivate, 31), values: map[string][]byte{}}
	p := newMentionPlugin(api.mentionTestAPI, &configuration{MentionLimits_OnOffBool: true, ThreadLockingEnabled: true})
	p.SetAPI(api)
	p.threadBot = model.Bot{UserId: model.NewId()}
	post := mentionPost(model.NewId(), "@channel")
	post.RootId = mentionRootID
	if err := p.sendMentionReview(post, p.evaluateThresholdMentions(post, p.getConfiguration())); err != nil {
		t.Fatal(err)
	}
	var id string
	for key := range api.values {
		id = strings.TrimPrefix(key, mentionReviewPrefix)
	}
	api.members = 101
	action := model.PostActionIntegrationRequest{
		UserId: post.UserId, ChannelId: post.ChannelId, TeamId: mentionTeamID,
		Context: map[string]any{"review_id": id, "action": "lock"},
	}
	data, _ := json.Marshal(action)
	r := httptest.NewRequest(http.MethodPost, mentionReviewPath, bytes.NewReader(data))
	r.Header.Set("Mattermost-User-Id", post.UserId)
	w := httptest.NewRecorder()
	p.ServeHTTP(nil, w, r)
	if w.Code != http.StatusConflict || len(api.reactions) != 0 {
		t.Fatalf("changed deny policy did not prevent lock: status=%d reactions=%v", w.Code, api.reactions)
	}
	api.members = 31
	api.denyPosting = true
	r = httptest.NewRequest(http.MethodPost, mentionReviewPath, bytes.NewReader(data))
	r.Header.Set("Mattermost-User-Id", post.UserId)
	w = httptest.NewRecorder()
	p.ServeHTTP(nil, w, r)
	if w.Code != http.StatusConflict || len(api.reactions) != 0 {
		t.Fatal("revoked posting permission must prevent the lock")
	}
	api.denyPosting = false
	r = httptest.NewRequest(http.MethodPost, mentionReviewPath, bytes.NewReader(data))
	r.Header.Set("Mattermost-User-Id", post.UserId)
	w = httptest.NewRecorder()
	p.ServeHTTP(nil, w, r)
	if w.Code != http.StatusOK || len(api.reactions) != 1 || len(api.values[mentionShortPrefix+post.UserId]) != 0 {
		t.Fatal("plain lock must succeed without changing the warning preference")
	}
}

func TestIntermediateMentionEditsAndIntegrations(t *testing.T) {
	api := &reviewTestAPI{mentionTestAPI: newMentionAPI(model.ChannelTypePrivate, 31), values: map[string][]byte{}}
	config := &configuration{MentionLimits_OnOffBool: true, ThreadLockingEnabled: true}
	p := newMentionPlugin(api.mentionTestAPI, config)
	p.SetAPI(api)
	p.threadBot = model.Bot{UserId: model.NewId()}
	post := mentionPost(model.NewId(), "@here update")
	post.RootId = mentionRootID
	if result, reason := p.MessageWillBeUpdated(nil, post, post.Clone()); result == nil || reason != "" || len(api.reactions) != 0 {
		t.Fatalf("intermediate edit must be allowed without locking: %q", reason)
	}
	if _, reason := p.MessageWillBePosted(nil, post); reason == "" || len(api.values) != 0 {
		t.Fatal("integration post requiring review must be rejected without a review action")
	}
	api.members = 101
	if _, reason := p.MessageWillBeUpdated(nil, post, post.Clone()); reason == "" {
		t.Fatal("above-deny edit must be rejected")
	}
}

func TestScheduledMentionAtCreation(t *testing.T) {
	api := newMentionAPI(model.ChannelTypePrivate, 31)
	p := newMentionPlugin(api, &configuration{MentionLimits_OnOffBool: true, ThreadLockingEnabled: true})
	p.threadBot = model.Bot{UserId: model.NewId()}
	scheduled := &model.ScheduledPost{Draft: model.Draft{
		UserId: model.NewId(), ChannelId: mentionChannelID, RootId: mentionRootID, Message: "@channel",
	}}
	if result, reason := p.ScheduledPostWillBeCreated(nil, scheduled); result != nil ||
		!strings.Contains(reason, "/thread lock-but-allow-channel") {
		t.Fatalf("intermediate scheduled reply should be rejected with locking guidance: %q", reason)
	}
	api.members = 101
	if result, reason := p.ScheduledPostWillBeCreated(nil, scheduled); result != nil || reason == "" {
		t.Fatal("above-deny scheduled post must be rejected")
	}
	if len(api.ephemeral) != 0 {
		t.Fatal("scheduling without an interactive session must not send a review action")
	}
	api.members = 31
	p.configuration.ThreadLockingEnabled = false
	if result, reason := p.ScheduledPostWillBeCreated(nil, scheduled); result != nil ||
		!strings.Contains(reason, "protection is unavailable") {
		t.Fatalf("scheduled reply should explain when thread locking is unavailable: %q", reason)
	}
	p.configuration.ThreadLockingEnabled = true
	scheduled.RootId = ""
	api.members = 31
	if result, reason := p.ScheduledPostWillBeCreated(nil, scheduled); result == nil || reason != "" {
		t.Fatalf("intermediate scheduled root should remain eligible for delivery-time protection: %q", reason)
	}
	if len(api.ephemeral) != 0 {
		t.Fatal("root scheduling must not create an early thread review")
	}
}

func TestScheduledReplyCanBeLockedBeforeRescheduling(t *testing.T) {
	api := &reviewTestAPI{mentionTestAPI: newMentionAPI(model.ChannelTypePrivate, 31), values: map[string][]byte{}}
	config := &configuration{MentionLimits_OnOffBool: true, ThreadLockingEnabled: true}
	p := newMentionPlugin(api.mentionTestAPI, config)
	p.SetAPI(api)
	p.threadBot = model.Bot{UserId: model.NewId()}
	userID := model.NewId()
	api.session = &model.Session{UserId: userID}
	context := &plugin.Context{SessionId: model.NewId()}
	scheduled := &model.ScheduledPost{Draft: model.Draft{
		UserId: userID, ChannelId: mentionChannelID, RootId: mentionRootID, Message: "@channel scheduled update",
	}}
	if result, reason := p.ScheduledPostWillBeCreated(context, scheduled); result != nil ||
		!strings.Contains(reason, "Use the thread notice to lock it") {
		t.Fatalf("scheduled reply should be rejected with a lock action: %q", reason)
	}
	if len(api.ephemeral) != 1 || api.ephemeral[0].RootId != mentionRootID ||
		!strings.Contains(api.ephemeral[0].Message, "schedule your message again") {
		t.Fatalf("expected a thread review explaining how to schedule after locking: %+v", api.ephemeral)
	}
	var reviewID string
	for key := range api.values {
		if strings.HasPrefix(key, mentionReviewPrefix) {
			reviewID = strings.TrimPrefix(key, mentionReviewPrefix)
		}
	}
	if !model.IsValidId(reviewID) {
		t.Fatal("scheduled lock review was not persisted")
	}
	action := model.PostActionIntegrationRequest{
		UserId: userID, ChannelId: mentionChannelID, TeamId: mentionTeamID,
		Context: map[string]any{"review_id": reviewID, "action": "lock"},
	}
	body, err := json.Marshal(action)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, mentionReviewPath, bytes.NewReader(body))
	request.Header.Set("Mattermost-User-Id", userID)
	response := httptest.NewRecorder()
	p.ServeHTTP(nil, response, request)
	if response.Code != http.StatusOK || len(api.ephemeral) != 2 ||
		!strings.Contains(api.ephemeral[1].Message, "Schedule your message again") {
		t.Fatalf("scheduled lock action did not confirm the next step: %d %q notices=%+v", response.Code, response.Body.String(), api.ephemeral)
	}
	if len(api.reactions) != 1 || api.reactions[0].EmojiName != threadMentionLockedEmoji {
		t.Fatalf("expected the thread to be locked for channel mentions: %+v", api.reactions)
	}
	if result, reason := p.ScheduledPostWillBeCreated(context, scheduled); result == nil || reason != "" {
		t.Fatalf("scheduled reply should be accepted after locking: %q", reason)
	}
}

func TestMentionReviewCannotWeakenFullLock(t *testing.T) {
	api := &reviewTestAPI{mentionTestAPI: newMentionAPI(model.ChannelTypePrivate, 31), values: map[string][]byte{}}
	config := &configuration{MentionLimits_OnOffBool: true, ThreadLockingEnabled: true}
	p := newMentionPlugin(api.mentionTestAPI, config)
	p.SetAPI(api)
	p.threadBot = model.Bot{UserId: model.NewId()}
	post := mentionPost(model.NewId(), "@all")
	post.RootId = mentionRootID
	decision := p.evaluateThresholdMentions(post, config)
	if err := p.sendMentionReview(post, decision); err != nil {
		t.Fatal(err)
	}
	var id string
	for key := range api.values {
		id = strings.TrimPrefix(key, mentionReviewPrefix)
	}
	api.reactions = []*model.Reaction{{PostId: mentionRootID, UserId: p.threadBot.UserId, EmojiName: threadLockedEmoji}}
	action := model.PostActionIntegrationRequest{
		UserId: post.UserId, ChannelId: post.ChannelId, TeamId: mentionTeamID,
		Context: map[string]any{"review_id": id, "action": "lock"},
	}
	data, _ := json.Marshal(action)
	r := httptest.NewRequest(http.MethodPost, mentionReviewPath, bytes.NewReader(data))
	r.Header.Set("Mattermost-User-Id", post.UserId)
	w := httptest.NewRecorder()
	p.ServeHTTP(nil, w, r)
	if w.Code == http.StatusOK || len(api.reactions) != 1 || api.reactions[0].EmojiName != threadLockedEmoji {
		t.Fatalf("full lock was weakened: status=%d reactions=%v", w.Code, api.reactions)
	}
}

func TestMentionReviewConcurrentCancelAndLockHaveOneWinner(t *testing.T) {
	for i := 0; i < 50; i++ {
		api := &reviewTestAPI{mentionTestAPI: newMentionAPI(model.ChannelTypePrivate, 31), values: map[string][]byte{}}
		auditChannelID := model.NewId()
		p := newMentionPlugin(api.mentionTestAPI, &configuration{
			MentionLimits_OnOffBool: true, ThreadLockingEnabled: true, AuditLevel: "all", AuditChannelID: auditChannelID,
		})
		p.SetAPI(api)
		p.threadBot = model.Bot{UserId: model.NewId()}
		post := mentionPost(model.NewId(), "@channel")
		post.RootId = mentionRootID
		if err := p.sendMentionReview(post, p.evaluateThresholdMentions(post, p.getConfiguration())); err != nil {
			t.Fatal(err)
		}
		var id string
		for key := range api.values {
			id = strings.TrimPrefix(key, mentionReviewPrefix)
		}
		results := map[string]*httptest.ResponseRecorder{}
		var mu sync.Mutex
		var start, done sync.WaitGroup
		start.Add(1)
		for _, action := range []string{"cancel", "lock"} {
			done.Add(1)
			go func() {
				defer done.Done()
				data, _ := json.Marshal(model.PostActionIntegrationRequest{
					UserId: post.UserId, ChannelId: post.ChannelId, TeamId: mentionTeamID,
					Context: map[string]any{"review_id": id, "action": action},
				})
				r := httptest.NewRequest(http.MethodPost, mentionReviewPath, bytes.NewReader(data))
				r.Header.Set("Mattermost-User-Id", post.UserId)
				w := httptest.NewRecorder()
				start.Wait()
				p.ServeHTTP(nil, w, r)
				mu.Lock()
				results[action] = w
				mu.Unlock()
			}()
		}
		start.Done()
		done.Wait()

		cancel, lock := results["cancel"], results["lock"]
		audits := 0
		for _, created := range api.created {
			if created.ChannelId == auditChannelID {
				audits++
			}
		}
		if len(api.values) != 0 {
			t.Fatalf("review was not consumed by the winner: %v", api.values)
		}
		switch {
		case lock.Code == http.StatusOK:
			if cancel.Code != http.StatusConflict || len(api.reactions) != 1 || audits != 1 {
				t.Fatalf("lock won but cancel=%d reactions=%d audits=%d", cancel.Code, len(api.reactions), audits)
			}
		case cancel.Code == http.StatusOK:
			var response model.PostActionIntegrationResponse
			if err := json.Unmarshal(cancel.Body.Bytes(), &response); err != nil || response.EphemeralText == "" {
				t.Fatalf("cancel won without a confirmation: %q", cancel.Body.String())
			}
			if lock.Code != http.StatusConflict || len(api.reactions) != 0 || audits != 0 {
				t.Fatalf("cancel won but lock=%d reactions=%d audits=%d", lock.Code, len(api.reactions), audits)
			}
		default:
			t.Fatalf("no winner: cancel=%d lock=%d", cancel.Code, lock.Code)
		}
	}
}
