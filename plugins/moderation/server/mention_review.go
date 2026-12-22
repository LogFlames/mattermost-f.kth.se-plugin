package main

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"net/http"
	"sync"
	"time"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/emoji"
	"github.com/mattermost/mattermost/server/public/model"
)

const (
	mentionReviewPrefix = "mention_review_"
	mentionShortPrefix  = "mention_short_"
	mentionReviewPath   = "/mentions/review"
	mentionReviewTTL    = 5 * time.Minute
)

type mentionReview struct {
	UserID    string `json:"user_id"`
	ChannelID string `json:"channel_id"`
	TeamID    string `json:"team_id"`
	RootID    string `json:"root_id"`
	Scheduled bool   `json:"scheduled,omitempty"`
	ExpiresAt int64  `json:"expires_at"`
}

func (p *Plugin) sendMentionReview(post *model.Post, decision mentionDecision) error {
	return p.sendMentionReviewFor(post, decision, false)
}

func (p *Plugin) sendScheduledMentionReview(post *model.Post, decision mentionDecision) error {
	return p.sendMentionReviewFor(post, decision, true)
}

func (p *Plugin) sendMentionReviewFor(post *model.Post, decision mentionDecision, scheduled bool) error {
	if post == nil || post.RootId == "" {
		return fmt.Errorf("a thread root is required")
	}
	mention := warningGlobalMention(post.Message)
	if mention == "" {
		return fmt.Errorf("a channel-wide mention is required")
	}
	short, appErr := p.API.KVGet(mentionShortPrefix + post.UserId)
	if appErr != nil {
		return fmt.Errorf("read mention warning preference: %w", appErr)
	}
	id := model.NewId()
	review := mentionReview{
		UserID: post.UserId, ChannelID: post.ChannelId, RootID: post.RootId,
		TeamID: decision.TeamID, Scheduled: scheduled, ExpiresAt: time.Now().Add(mentionReviewTTL).UnixMilli(),
	}
	data, err := json.Marshal(review)
	if err != nil {
		return fmt.Errorf("encode mention review: %w", err)
	}
	if appErr = p.API.KVSetWithExpiry(mentionReviewPrefix+id, data, int64(mentionReviewTTL.Seconds())); appErr != nil {
		return fmt.Errorf("store mention review: %w", appErr)
	}
	message := ""
	if len(short) == 0 {
		if scheduled {
			message = fmt.Sprintf("Channel-wide mentions can cause members to follow the thread and receive notifications for all replies. For that reason, you must lock this thread to only `%s` replies before scheduling this message.\n\n", mention)
		} else {
			message = fmt.Sprintf("Channel-wide mentions can cause members to follow the thread and receive notifications for all replies. For that reason, you must lock this thread to only `%s` messages to be able to send your message.\n\n", mention)
		}
	}
	if scheduled {
		message += fmt.Sprintf("Do you want to lock this thread so only `%s` replies are allowed?\n\nAfter locking, schedule your message again.", mention)
	} else {
		message += fmt.Sprintf("Do you want to lock this thread so only `%s` replies are allowed?\n\nAfter locking, click **Retry** to send your message.", mention)
	}
	if !scheduled && len(short) == 0 && p.canSuggestAtChannel(post, p.getConfiguration(), decision.TeamID) {
		message += "\n\nAlternatively, use `/at-channel <message>` in this thread to post your message in the current channel with a link to this thread."
	}
	makeAction := func(actionID, label, action string) *model.PostAction {
		return &model.PostAction{
			Id: actionID, Name: label, Type: model.PostActionTypeButton,
			Integration: &model.PostActionIntegration{
				URL:     "/plugins/" + p.API.GetPluginID() + mentionReviewPath,
				Context: map[string]any{"review_id": id, "action": action},
			},
		}
	}
	notification := &model.Post{UserId: p.pluginBot.UserId, ChannelId: post.ChannelId, RootId: post.RootId, Message: message}
	actions := []*model.PostAction{
		makeAction("lock", "Lock thread", "lock"),
		makeAction("cancel", "Don't lock", "cancel"),
	}
	if len(short) == 0 {
		actions = append(actions, makeAction("lockshort", "Lock & shorten warning next time", "lock_short"))
	}
	notification.AddProp(model.PostPropsAttachments, []*model.MessageAttachment{{
		Actions: actions,
	}})
	if p.API.SendEphemeralPost(post.UserId, notification) == nil {
		if appErr := p.API.KVDelete(mentionReviewPrefix + id); appErr != nil {
			p.reportError("Could not remove unsent mention review", "user_id", post.UserId, "channel_id", post.ChannelId, "error", appErr)
		}
		return fmt.Errorf("send mention review returned no result")
	}
	return nil
}

// mentionReviewLock serializes the load, thread mutation, and consumption of one
// review so concurrent cancel and lock actions have exactly one winner. It is
// in-process only and assumes a single Mattermost server node.
func (p *Plugin) mentionReviewLock(id string) *sync.Mutex {
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(id))
	return &p.mentionReviewLocks[hash.Sum32()%uint32(len(p.mentionReviewLocks))]
}

func (p *Plugin) loadMentionReview(id string) (mentionReview, []byte, error) {
	var review mentionReview
	if !model.IsValidId(id) {
		return review, nil, fmt.Errorf("invalid review ID")
	}
	data, appErr := p.API.KVGet(mentionReviewPrefix + id)
	if appErr != nil {
		p.reportError("Could not load mention review", "review_id", id, "error", appErr)
		return review, nil, fmt.Errorf("load mention review: %w", appErr)
	}
	if len(data) == 0 {
		return review, nil, fmt.Errorf("mention review expired")
	}
	if err := json.Unmarshal(data, &review); err != nil || time.Now().UnixMilli() >= review.ExpiresAt {
		return review, nil, fmt.Errorf("invalid or expired mention review")
	}
	return review, data, nil
}

func (p *Plugin) serveMentionReview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var request model.PostActionIntegrationRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&request); err != nil {
		http.Error(w, "Invalid review request", http.StatusBadRequest)
		return
	}
	id, _ := request.Context["review_id"].(string)
	action, _ := request.Context["action"].(string)
	if action != "lock" && action != "lock_short" && action != "cancel" {
		http.Error(w, "Invalid review action", http.StatusBadRequest)
		return
	}
	lock := p.mentionReviewLock(id)
	lock.Lock()
	defer lock.Unlock()
	review, data, err := p.loadMentionReview(id)
	if err != nil {
		http.Error(w, "This review expired; retry the post.", http.StatusConflict)
		return
	}
	if r.Header.Get("Mattermost-User-Id") != review.UserID || request.UserId != review.UserID ||
		request.ChannelId != review.ChannelID || request.TeamId != review.TeamID {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	if action == "cancel" {
		consumed, appErr := p.API.KVCompareAndDelete(mentionReviewPrefix+id, data)
		if appErr != nil || !consumed {
			if appErr != nil {
				p.reportError("Could not cancel mention review", "user_id", review.UserID, "channel_id", review.ChannelID, "error", appErr)
			}
			http.Error(w, "This review was already used or could not be cancelled.", http.StatusConflict)
			return
		}
		message := "Thread not locked. Your message was not sent."
		if review.Scheduled {
			message = "Thread not locked. Your scheduled message was not created."
		}
		_ = json.NewEncoder(w).Encode(model.PostActionIntegrationResponse{EphemeralText: message})
		return
	}
	config := p.getConfiguration()
	if !config.MentionLimits_OnOffBool || !config.ThreadLockingEnabled || p.getThreadBotID() == "" ||
		!p.API.HasPermissionToChannel(review.UserID, review.ChannelID, model.PermissionCreatePost) {
		http.Error(w, "Posting or thread locking is no longer available.", http.StatusConflict)
		return
	}
	if err := emoji.Require(p.API, threadMentionLockedEmoji); err != nil {
		p.reportError("Could not verify mention-lock emoji", "emoji", threadMentionLockedEmoji, "channel_id", review.ChannelID, "error", err)
		http.Error(w, "Thread locking is unavailable; contact an administrator.", http.StatusServiceUnavailable)
		return
	}
	root, err := p.threadRoot(review.RootID)
	if err != nil || root.Id != review.RootID || root.ChannelId != review.ChannelID {
		http.Error(w, "The thread is no longer available.", http.StatusConflict)
		return
	}
	post := &model.Post{UserId: review.UserID, ChannelId: review.ChannelID, RootId: review.RootID, Message: "@channel"}
	decision := p.evaluateThresholdMentions(post, config)
	if decision.Action != mentionLock || decision.TeamID != review.TeamID {
		http.Error(w, "The mention policy changed; retry the post.", http.StatusConflict)
		return
	}
	changed, err := p.setThreadLockMode(root, threadMentionLockedEmoji, true)
	if err != nil || !p.threadAllowsMentions(post, root.Id) {
		p.reportError("Could not lock thread after mention review; outcome may be partial", "root_id", root.Id, "channel_id", root.ChannelId, "user_id", review.UserID, "error", err)
		http.Error(w, "Could not lock the thread; check it and try again.", http.StatusConflict)
		return
	}
	if changed {
		p.audit(fmt.Sprintf("User `%s` locked thread `%s` in channel `%s` after mention review.", review.UserID, root.Id, root.ChannelId))
	}
	consumed, appErr := p.API.KVCompareAndDelete(mentionReviewPrefix+id, data)
	if appErr != nil || !consumed {
		if appErr != nil {
			p.reportError("Could not consume mention review", "user_id", review.UserID, "channel_id", review.ChannelID, "error", appErr)
		}
		http.Error(w, "This review was already used or could not be saved.", http.StatusConflict)
		return
	}
	message := "Thread locked. Click **Retry** to send your message."
	if review.Scheduled {
		message = "Thread locked. Schedule your message again."
	}
	if action == "lock_short" {
		if appErr := p.API.KVSet(mentionShortPrefix+review.UserID, []byte("1")); appErr != nil {
			p.reportError("Could not save mention warning preference", "user_id", review.UserID, "error", appErr)
			message += " Your shorter-warning preference could not be saved."
		}
	}
	if !p.sendThreadLockNotice(review.UserID, review.ChannelID, review.RootID, message) {
		http.Error(w, "Could not deliver confirmation; check the thread before retrying.", http.StatusServiceUnavailable)
		return
	}
	_ = json.NewEncoder(w).Encode(model.PostActionIntegrationResponse{})
}
