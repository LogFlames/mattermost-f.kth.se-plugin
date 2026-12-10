package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/bot"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/worker"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/pluginapi/cluster"
)

const (
	unfollowJobPrefix    = "mention_unfollow_"
	unfollowPostProp     = "fysik_mention_unfollow"
	unfollowPageSize     = 100
	unfollowJobTTL       = 7 * 24 * time.Hour
	unfollowPendingTTL   = 5 * time.Minute
	unfollowMaxTries     = 5
	unfollowInitialDelay = 10 * time.Second
)

type unfollowJob struct {
	ID          string          `json:"id"`
	AuthorID    string          `json:"author_id"`
	ChannelID   string          `json:"channel_id"`
	TeamID      string          `json:"team_id"`
	PostID      string          `json:"post_id,omitempty"`
	CreatedAt   int64           `json:"created_at"`
	NextAttempt int64           `json:"next_attempt,omitempty"`
	Attempts    int             `json:"attempts,omitempty"`
	Page        int             `json:"page,omitempty"`
	Handled     map[string]bool `json:"handled,omitempty"`
}

type unfollowHTTPError struct {
	userID string
	action string
	status int
}

func (e *unfollowHTTPError) Error() string {
	return fmt.Sprintf("%s for user %s returned HTTP %d", e.action, e.userID, e.status)
}

func (e *unfollowHTTPError) Unwrap() error {
	if e.status < 100 || e.status > 599 {
		return nil
	}
	return model.NewAppError("automatic unfollow", "unfollow.http_error", nil, "", e.status)
}

func (p *Plugin) setupUnfollowBot() error {
	p.unfollowLock.Lock()
	p.unfollowBot = model.Bot{}
	p.unfollowLock.Unlock()
	if _, err := p.unfollowSiteURL(); err != nil {
		return err
	}
	account, err := bot.Ensure(p.API, model.Bot{
		Username: "f.kth.se-moderation-unfollow-bot", DisplayName: "Thread notification protection",
		Description: "Protects new threads from automatic channel-mention follows.",
	})
	if err != nil {
		return err
	}
	user, appErr := p.API.GetUser(account.UserId)
	if appErr != nil || user == nil {
		return fmt.Errorf("load unfollow bot user: %v", appErr)
	}
	roles := strings.Fields(user.GetRawRoles())
	if !slices.Contains(roles, model.SystemAdminRoleId) {
		roles = append(roles, model.SystemAdminRoleId)
		user, appErr = p.API.UpdateUserRoles(user.Id, strings.Join(roles, " "))
		if appErr != nil || user == nil {
			return fmt.Errorf("grant unfollow bot system administrator role: %v", appErr)
		}
	}
	// REST authentication is deferred to the job worker: the server's HTTP
	// listener is often not reachable yet during plugin activation (HTTP 502).
	p.unfollowLock.Lock()
	p.unfollowBot = *account
	p.unfollowLock.Unlock()
	return nil
}

func (p *Plugin) unfollowSiteURL() (string, error) {
	config := p.API.GetConfig()
	if config == nil || config.ServiceSettings.SiteURL == nil {
		return "", errors.New("Mattermost SiteURL is required")
	}
	raw := strings.TrimRight(*config.ServiceSettings.SiteURL, "/")
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("Mattermost SiteURL must be an absolute HTTP(S) URL without credentials, query, or fragment")
	}
	if u.Scheme == "http" {
		ip := net.ParseIP(u.Hostname())
		if u.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback()) {
			return "", errors.New("Mattermost SiteURL must use HTTPS except on loopback")
		}
	}
	return raw, nil
}

func (p *Plugin) unfollowBotID() string {
	p.unfollowLock.RLock()
	defer p.unfollowLock.RUnlock()
	return p.unfollowBot.UserId
}

func (p *Plugin) startUnfollowWorker() error {
	lock, err := cluster.NewMutex(p.API, "mention_unfollow_worker")
	if err != nil {
		return err
	}
	p.unfollowWorker = worker.Start(context.Background(), func(ctx context.Context) {
		for {
			if _, ok := worker.Wait(ctx, nil, 10*time.Second); !ok {
				return
			}
			if err := lock.LockWithContext(ctx); err != nil {
				return
			}
			p.runUnfollowJobs(ctx)
			lock.Unlock()
		}
	})
	return nil
}

func (p *Plugin) saveUnfollowJob(job *unfollowJob) error {
	data, err := json.Marshal(job)
	if err != nil {
		return err
	}
	if appErr := p.API.KVSet(unfollowJobPrefix+job.ID, data); appErr != nil {
		return appErr
	}
	return nil
}

func (p *Plugin) queueUnfollow(post *model.Post, decision mentionDecision) error {
	botID := p.unfollowBotID()
	if p.unfollowWorker == nil || botID == "" || decision.TeamID == "" ||
		!p.API.HasPermissionTo(botID, model.PermissionEditOtherUsers) ||
		!p.API.HasPermissionToChannel(botID, post.ChannelId, model.PermissionReadChannelContent) {
		return errors.New("unfollow protection is unavailable for this channel")
	}
	now := time.Now()
	job := &unfollowJob{
		ID: model.NewId(), AuthorID: post.UserId, ChannelID: post.ChannelId,
		TeamID: decision.TeamID, CreatedAt: now.UnixMilli(),
		NextAttempt: now.Add(unfollowInitialDelay).UnixMilli(),
	}
	if err := p.saveUnfollowJob(job); err != nil {
		return fmt.Errorf("queue unfollow job: %w", err)
	}
	post.AddProp(unfollowPostProp, job.ID)
	return nil
}

func (p *Plugin) recordUnfollowRoot(post *model.Post) {
	if post == nil || post.RootId != "" || !model.IsValidId(post.Id) || !p.getConfiguration().MentionLimits_OnOffBool {
		return
	}
	id, ok := post.GetProp(unfollowPostProp).(string)
	if !ok || !model.IsValidId(id) {
		return
	}
	key := unfollowJobPrefix + id
	data, appErr := p.API.KVGet(key)
	if appErr != nil {
		p.reportError("Could not read unfollow job for posted root", "root_id", post.Id, "channel_id", post.ChannelId, "error", appErr)
		return
	}
	if len(data) == 0 {
		return
	}
	var job unfollowJob
	if err := json.Unmarshal(data, &job); err != nil {
		p.reportError("Could not decode unfollow job for posted root", "root_id", post.Id, "channel_id", post.ChannelId, "error", err)
		return
	}
	if job.ID != id || job.PostID != "" || job.ChannelID != post.ChannelId || job.AuthorID != post.UserId ||
		!p.getConfiguration().limits.autoUnfollow(job.TeamID) {
		return
	}
	job.PostID = post.Id
	updated, err := json.Marshal(&job)
	if err != nil {
		p.reportError("Could not encode unfollow job for posted root", "root_id", post.Id, "channel_id", post.ChannelId, "error", err)
		return
	}
	if _, appErr := p.API.KVCompareAndSet(key, data, updated); appErr != nil {
		p.reportError("Could not associate unfollow job with posted root", "root_id", post.Id, "channel_id", post.ChannelId, "error", appErr)
	}
}

func (p *Plugin) notifyChannelMentionReplyProtection(post *model.Post) {
	if post == nil || post.RootId != "" || !model.IsValidId(post.Id) {
		return
	}
	jobID, ok := post.GetProp(unfollowPostProp).(string)
	if !ok || !model.IsValidId(jobID) || !slices.Contains(globalMentions(post.Message), "@channel") {
		return
	}
	config := p.getConfiguration()
	if !config.MentionLimits_OnOffBool {
		return
	}
	channel, appErr := p.API.GetChannel(post.ChannelId)
	if appErr != nil || channel == nil {
		p.reportError("Could not load channel for thread notification notice", "root_id", post.Id, "channel_id", post.ChannelId, "error", appErr)
		return
	}
	if channel.TeamId == "" || !config.limits.autoUnfollow(channel.TeamId) {
		return
	}
	var channelType string
	switch channel.Type {
	case model.ChannelTypeOpen:
		channelType = "public"
	case model.ChannelTypePrivate:
		channelType = "private"
	default:
		return
	}
	message := fmt.Sprintf("Because this is a large %s channel, replies to this thread won't notify everyone. Your `@channel` mention still works as usual.", channelType)
	if p.API.SendEphemeralPost(post.UserId, &model.Post{
		UserId: p.pluginBot.UserId, ChannelId: post.ChannelId, RootId: post.Id, Message: message,
	}) == nil {
		p.reportError("Could not notify author about thread notification protection", "user_id", post.UserId, "channel_id", post.ChannelId, "root_id", post.Id)
	}
}

type unfollowREST struct {
	plugin  *Plugin
	client  *model.Client4
	session *model.Session
	botID   string
}

func (r *unfollowREST) close() {
	if r.session != nil {
		if appErr := r.plugin.API.RevokeSession(r.session.Id); appErr != nil {
			r.plugin.reportError("Could not revoke unfollow bot session", "error", appErr)
		}
		r.session = nil
		r.client = nil
	}
}

func (r *unfollowREST) ensureSession(ctx context.Context) error {
	if r.session != nil && r.session.ExpiresAt > time.Now().Add(time.Minute).UnixMilli() {
		return nil
	}
	r.close()
	siteURL, err := r.plugin.unfollowSiteURL()
	if err != nil {
		return err
	}
	botID := r.botID
	if botID == "" {
		botID = r.plugin.unfollowBotID()
	}
	user, appErr := r.plugin.API.GetUser(botID)
	if appErr != nil || user == nil || !user.IsBot || user.DeleteAt != 0 || !user.IsSystemAdmin() {
		return errors.New("unfollow bot is unavailable or lacks the system administrator role")
	}
	session := &model.Session{UserId: user.Id, Roles: user.GetRawRoles(), ExpiresAt: time.Now().Add(10 * time.Minute).UnixMilli()}
	session.AddProp(model.SessionPropIsBot, model.SessionPropIsBotValue)
	session, appErr = r.plugin.API.CreateSession(session)
	if appErr != nil || session == nil || session.Token == "" {
		return errors.New("could not create unfollow bot session")
	}
	r.session = session
	r.client = model.NewAPIv4Client(siteURL)
	r.client.SetToken(session.Token)
	r.client.HTTPClient = &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	me, response, err := r.client.GetMe(ctx, "")
	if err != nil || me == nil || me.Id != user.Id {
		status := 0
		if response != nil {
			status = response.StatusCode
		}
		r.close()
		return fmt.Errorf("unfollow bot REST authentication failed (HTTP %d)", status)
	}
	return nil
}

var individualMentionPattern = regexp.MustCompile(`(?i)@([a-z0-9][a-z0-9._-]*)`)

func mentionedNames(thread *model.PostList) map[string]bool {
	names := make(map[string]bool)
	for _, post := range thread.Posts {
		if post == nil || post.DeleteAt != 0 {
			continue
		}
		for _, match := range individualMentionPattern.FindAllStringSubmatch(post.Message, -1) {
			names[strings.ToLower(match[1])] = true
		}
	}
	return names
}

func mentionedGroupMembers(api interface {
	GetGroupByName(string) (*model.Group, *model.AppError)
	GetGroupMemberUsers(string, int, int) ([]*model.User, *model.AppError)
}, names map[string]bool) (map[string]bool, error) {
	members := make(map[string]bool)
	for name := range names {
		if name == "channel" || name == "all" || name == "here" {
			continue
		}
		group, appErr := api.GetGroupByName(name)
		if appErr != nil {
			if appErr.StatusCode == http.StatusNotFound {
				continue
			}
			return nil, fmt.Errorf("resolve mentioned group %q: %w", name, appErr)
		}
		if group == nil {
			return nil, fmt.Errorf("resolve mentioned group %q returned no result", name)
		}
		for page := 0; ; page++ {
			users, appErr := api.GetGroupMemberUsers(group.Id, page, unfollowPageSize)
			if appErr != nil {
				return nil, fmt.Errorf("load mentioned group %s: %w", group.Id, appErr)
			}
			for _, user := range users {
				if user != nil {
					members[user.Id] = true
				}
			}
			if len(users) < unfollowPageSize {
				break
			}
		}
	}
	return members, nil
}

func userMentioned(user *model.User, names map[string]bool, thread *model.PostList) bool {
	if names[strings.ToLower(user.Username)] {
		return true
	}
	for _, key := range user.GetMentionKeys() {
		key = strings.ToLower(key)
		for _, post := range thread.Posts {
			if post != nil && post.DeleteAt == 0 && strings.Contains(strings.ToLower(post.Message), key) {
				return true
			}
		}
	}
	return false
}

func (p *Plugin) runUnfollowJobs(ctx context.Context) {
	var keys []string
	for page := 0; ; page++ {
		batch, appErr := p.API.KVList(page, unfollowPageSize)
		if appErr != nil {
			p.reportError("Could not list unfollow jobs", "error", appErr)
			return
		}
		for _, key := range batch {
			if strings.HasPrefix(key, unfollowJobPrefix) {
				keys = append(keys, key)
			}
		}
		if len(batch) < unfollowPageSize {
			break
		}
	}
	rest := &unfollowREST{plugin: p}
	defer rest.close()
	for _, key := range keys {
		if ctx.Err() != nil {
			return
		}
		data, appErr := p.API.KVGet(key)
		if appErr != nil {
			p.reportError("Could not read unfollow job", "job_key", key, "error", appErr)
			continue
		}
		if len(data) == 0 {
			continue
		}
		var job unfollowJob
		if err := json.Unmarshal(data, &job); err != nil || key != unfollowJobPrefix+job.ID || !model.IsValidId(job.ID) {
			p.reportError("Invalid unfollow job", "job_key", key)
			continue
		}
		config := p.getConfiguration()
		ttl := unfollowJobTTL
		if job.PostID == "" {
			ttl = unfollowPendingTTL
		}
		expired := time.Now().UnixMilli() >= job.CreatedAt+ttl.Milliseconds()
		if !config.MentionLimits_OnOffBool || !config.limits.autoUnfollow(job.TeamID) || expired {
			if expired && job.PostID != "" {
				p.reportError("Unfollow job expired; protection may be partial", "root_id", job.PostID, "channel_id", job.ChannelID, "team_id", job.TeamID)
			}
			if appErr := p.API.KVDelete(key); appErr != nil {
				p.reportError("Could not remove unfollow job", "job_key", key, "error", appErr)
			}
			continue
		}
		if time.Now().UnixMilli() < job.NextAttempt {
			continue
		}
		done, err := p.runUnfollowJob(ctx, rest, &job)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			job.Attempts++
			fields := []any{"root_id", job.PostID, "channel_id", job.ChannelID, "team_id", job.TeamID, "attempt", job.Attempts, "error", err}
			var httpErr *unfollowHTTPError
			if errors.As(err, &httpErr) {
				fields = append(fields, "user_id", httpErr.userID)
			}
			p.reportError("Unfollow job failed; outcome may be partial or unknown", fields...)
			if job.Attempts >= unfollowMaxTries {
				done = true
			} else {
				job.NextAttempt = time.Now().Add(time.Duration(job.Attempts) * 10 * time.Second).UnixMilli()
			}
		}
		if done {
			if appErr := p.API.KVDelete(key); appErr != nil {
				p.reportError("Could not remove completed unfollow job", "job_key", key, "error", appErr)
			}
		} else if err := p.saveUnfollowJob(&job); err != nil {
			p.reportError("Could not save unfollow job; outcome may be partial", "job_key", key, "channel_id", job.ChannelID, "error", err)
		}
	}
}

func (p *Plugin) findUnfollowRoot(job *unfollowJob) (*model.Post, error) {
	if job.PostID != "" {
		post, appErr := p.API.GetPost(job.PostID)
		if appErr != nil {
			return nil, appErr
		}
		return post, nil
	}
	for page := 0; page < 20; page++ {
		list, appErr := p.API.GetPostsForChannel(job.ChannelID, page, unfollowPageSize)
		if appErr != nil {
			return nil, appErr
		}
		if list == nil {
			return nil, errors.New("channel post lookup returned no result")
		}
		for _, id := range list.Order {
			post := list.Posts[id]
			if post == nil {
				continue
			}
			if post.CreateAt < job.CreatedAt-1000 {
				return nil, nil
			}
			if post.RootId == "" && post.UserId == job.AuthorID && post.ChannelId == job.ChannelID && post.GetProp(unfollowPostProp) == job.ID {
				return post, nil
			}
		}
		if len(list.Order) < unfollowPageSize {
			return nil, nil
		}
	}
	return nil, errors.New("could not locate post within bounded channel scan")
}

func (p *Plugin) runUnfollowJob(ctx context.Context, rest *unfollowREST, job *unfollowJob) (bool, error) {
	root, err := p.findUnfollowRoot(job)
	if err != nil {
		return false, err
	}
	if root == nil {
		job.NextAttempt = time.Now().Add(10 * time.Second).UnixMilli()
		return false, nil
	}
	job.PostID = root.Id
	if root.DeleteAt != 0 {
		return true, nil
	}
	if root.RootId != "" || root.ChannelId != job.ChannelID || root.UserId != job.AuthorID || root.GetProp(unfollowPostProp) != job.ID {
		p.reportError("Unfollow job target changed; protection may be incomplete", "root_id", root.Id, "channel_id", job.ChannelID, "team_id", job.TeamID)
		return true, nil
	}
	if !p.API.HasPermissionToChannel(job.AuthorID, job.ChannelID, model.PermissionCreatePost) {
		p.reportError("Unfollow job stopped because the author can no longer post", "root_id", root.Id, "channel_id", job.ChannelID, "user_id", job.AuthorID)
		return true, nil
	}
	config := p.getConfiguration()
	decision := p.evaluateThresholdMentions(root, config)
	if decision.Layer == "unverified" {
		return false, errors.New("could not recheck mention policy")
	}
	if decision.Action == mentionReject {
		p.reportError("Unfollow protection stopped because the mention policy now denies the post", "root_id", root.Id, "channel_id", root.ChannelId, "team_id", job.TeamID)
		return true, nil
	}
	if decision.TeamID != job.TeamID || decision.Action != mentionLock {
		return true, nil
	}
	thread, appErr := p.API.GetPostThread(root.Id)
	if appErr != nil || thread == nil {
		return false, fmt.Errorf("load thread: %v", appErr)
	}
	if err := rest.ensureSession(ctx); err != nil {
		return false, err
	}
	members, appErr := p.API.GetChannelMembers(job.ChannelID, job.Page, unfollowPageSize)
	if appErr != nil {
		return false, fmt.Errorf("load channel members: %w", appErr)
	}
	names := mentionedNames(thread)
	groupMembers, err := mentionedGroupMembers(p.API, names)
	if err != nil {
		return false, err
	}
	authors := map[string]bool{root.UserId: true}
	for _, reply := range thread.Posts {
		if reply != nil && reply.DeleteAt == 0 {
			authors[reply.UserId] = true
		}
	}
	for _, member := range members {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		config = p.getConfiguration()
		if !config.MentionLimits_OnOffBool || !config.limits.autoUnfollow(job.TeamID) {
			return true, nil
		}
		if job.Handled[member.UserId] || authors[member.UserId] || groupMembers[member.UserId] || member.NotifyProps[model.ChannelAutoFollowThreads] == model.ChannelAutoFollowThreadsOn {
			continue
		}
		user, appErr := p.API.GetUser(member.UserId)
		if appErr != nil || user == nil {
			return false, fmt.Errorf("load channel member %s: %v", member.UserId, appErr)
		}
		if user.DeleteAt != 0 || user.IsBot || user.NotifyProps[model.ChannelMentionAutoFollowThreadsProp] == "false" || userMentioned(user, names, thread) {
			continue
		}
		followed, response, err := rest.client.GetUserThread(ctx, member.UserId, job.TeamID, root.Id, false)
		if err != nil && (response == nil || response.StatusCode != http.StatusNotFound) {
			status := 0
			if response != nil {
				status = response.StatusCode
			}
			return false, &unfollowHTTPError{userID: member.UserId, action: "check thread", status: status}
		}
		if err == nil && followed == nil {
			return false, fmt.Errorf("check thread for user %s returned no result", member.UserId)
		}
		if followed != nil && followed.LastViewedAt > 0 {
			continue
		}
		config = p.getConfiguration()
		if !config.MentionLimits_OnOffBool || !config.limits.autoUnfollow(job.TeamID) {
			return true, nil
		}
		if !p.API.HasPermissionToChannel(job.AuthorID, job.ChannelID, model.PermissionCreatePost) {
			return false, errors.New("author lost posting permission during unfollowing")
		}
		currentMember, appErr := p.API.GetChannelMember(job.ChannelID, member.UserId)
		if appErr != nil {
			if appErr.StatusCode == http.StatusNotFound {
				continue
			}
			return false, fmt.Errorf("recheck channel member %s: %w", member.UserId, appErr)
		}
		if currentMember == nil {
			return false, fmt.Errorf("recheck channel member %s returned no result", member.UserId)
		}
		if currentMember.NotifyProps[model.ChannelAutoFollowThreads] == model.ChannelAutoFollowThreadsOn {
			continue
		}
		response, err = rest.client.UpdateThreadFollowForUser(ctx, member.UserId, job.TeamID, root.Id, false)
		if err != nil {
			status := 0
			if response != nil {
				status = response.StatusCode
			}
			return false, &unfollowHTTPError{userID: member.UserId, action: "unfollow", status: status}
		}
		if job.Handled == nil {
			job.Handled = make(map[string]bool)
		}
		job.Handled[member.UserId] = true
		if err := p.saveUnfollowJob(job); err != nil {
			return false, fmt.Errorf("save unfollow progress after user %s: %w", member.UserId, err)
		}
	}
	job.Attempts = 0
	job.Page++
	job.NextAttempt = 0
	if len(members) < unfollowPageSize {
		p.audit(fmt.Sprintf("Processed automatic thread unfollowing for root `%s` in channel `%s`.", root.Id, root.ChannelId))
		return true, nil
	}
	return false, nil
}
