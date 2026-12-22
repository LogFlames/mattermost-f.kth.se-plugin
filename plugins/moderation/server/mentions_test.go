package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/mentions"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

var (
	mentionTeamID    = model.NewId()
	mentionChannelID = model.NewId()
	mentionRootID    = model.NewId()
)

type mentionTestAPI struct {
	plugin.API
	channel             *model.Channel
	members             int64
	bots                map[string]bool
	sysAdmins           map[string]bool
	teamAdmins          map[string]bool
	channelAdmins       map[string]bool
	created             []*model.Post
	ephemeral           []*model.Post
	ephemeralRecipients []string
	reactions           []*model.Reaction
	logged              int
	failReaction        bool
}

func newMentionAPI(channelType model.ChannelType, members int64) *mentionTestAPI {
	return &mentionTestAPI{
		channel: &model.Channel{Id: mentionChannelID, TeamId: mentionTeamID, Type: channelType},
		members: members, bots: map[string]bool{}, sysAdmins: map[string]bool{}, teamAdmins: map[string]bool{}, channelAdmins: map[string]bool{},
	}
}

func (a *mentionTestAPI) LogError(string, ...any) { a.logged++ }
func (a *mentionTestAPI) LogDebug(string, ...any) {}
func (a *mentionTestAPI) GetUser(id string) (*model.User, *model.AppError) {
	return &model.User{Id: id, IsBot: a.bots[id]}, nil
}
func (a *mentionTestAPI) GetChannel(string) (*model.Channel, *model.AppError) { return a.channel, nil }
func (a *mentionTestAPI) GetChannelStats(string) (*model.ChannelStats, *model.AppError) {
	return &model.ChannelStats{ChannelId: mentionChannelID, MemberCount: a.members}, nil
}
func (a *mentionTestAPI) HasPermissionTo(id string, _ *model.Permission) bool { return a.sysAdmins[id] }
func (a *mentionTestAPI) HasPermissionToTeam(id string, _ string, _ *model.Permission) bool {
	return a.teamAdmins[id]
}
func (a *mentionTestAPI) HasPermissionToChannel(id string, _ string, permission *model.Permission) bool {
	return permission.Id == model.PermissionCreatePost.Id || a.channelAdmins[id]
}
func (a *mentionTestAPI) SendEphemeralPost(userID string, post *model.Post) *model.Post {
	a.ephemeral = append(a.ephemeral, post)
	a.ephemeralRecipients = append(a.ephemeralRecipients, userID)
	return post
}
func (a *mentionTestAPI) CreatePost(post *model.Post) (*model.Post, *model.AppError) {
	a.created = append(a.created, post)
	return post, nil
}
func (a *mentionTestAPI) GetPost(id string) (*model.Post, *model.AppError) {
	return &model.Post{Id: id, ChannelId: mentionChannelID}, nil
}
func (a *mentionTestAPI) GetTeam(string) (*model.Team, *model.AppError) {
	return &model.Team{Id: mentionTeamID, Name: "fysik"}, nil
}
func (a *mentionTestAPI) GetConfig() *model.Config {
	url := "https://mattermost.example.test/"
	return &model.Config{ServiceSettings: model.ServiceSettings{SiteURL: &url}}
}
func (a *mentionTestAPI) GetReactions(string) ([]*model.Reaction, *model.AppError) {
	return a.reactions, nil
}
func (a *mentionTestAPI) AddReaction(reaction *model.Reaction) (*model.Reaction, *model.AppError) {
	if a.failReaction {
		return nil, &model.AppError{StatusCode: http.StatusInternalServerError}
	}
	a.reactions = append(a.reactions, reaction)
	return reaction, nil
}

func intp(v int) *int { return &v }

func newMentionPlugin(api *mentionTestAPI, config *configuration) *Plugin {
	p := &Plugin{configuration: config, pluginBot: model.Bot{UserId: model.NewId()}}
	p.SetAPI(api)
	return p
}

func mentionPost(user, message string) *model.Post {
	return &model.Post{UserId: user, ChannelId: mentionChannelID, Message: message}
}

func TestHasGlobalMention(t *testing.T) {
	for message, want := range map[string]bool{
		"@channel": true, "hej @ALL, läs detta": true, "(@here)": true,
		"@channel.": true, "line\n@here": true, "mail a@channel.com": false,
		"@channeling": false, "@channel.name": false, "`@channel` inline": false,
		"```\n@channel\n```": false, "```\n@channel": false, "see /@all": false,
		"no mention at all": false, "`code` then @here": true, "@all-hands": false,
		"https://x.test/@channel/y": false,
	} {
		if got := mentions.HasGlobal(message); got != want {
			t.Errorf("%q: got %t, want %t", message, got, want)
		}
	}
}

func TestMentionThresholdsAndInheritance(t *testing.T) {
	other := model.NewId()
	config := mentionLimitsConfig{
		Defaults: typeLimits{
			RequireLock: channelTypeLimits{Private: limitValues{User: intp(40)}},
			Deny:        channelTypeLimits{Private: limitValues{User: intp(90)}},
		},
		Teams: map[string]typeLimits{mentionTeamID: {
			RequireLock: channelTypeLimits{Public: limitValues{User: intp(50), ChannelAdmin: intp(10)}},
			Deny:        channelTypeLimits{Public: limitValues{User: intp(80), ChannelAdmin: intp(80)}},
		}},
	}
	for _, tc := range []struct {
		name        string
		team        string
		channelType model.ChannelType
		level       mentionLevel
		deny        bool
		want        int
	}{
		{"public default require lock", other, model.ChannelTypeOpen, levelUser, false, 30},
		{"public default deny", other, model.ChannelTypeOpen, levelUser, true, 30},
		{"private inherited", other, model.ChannelTypePrivate, levelUser, false, 40},
		{"private inherited deny", mentionTeamID, model.ChannelTypePrivate, levelUser, true, 90},
		{"team override", mentionTeamID, model.ChannelTypeOpen, levelUser, false, 50},
		{"higher role keeps lower allowance", mentionTeamID, model.ChannelTypeOpen, levelChannelAdmin, false, 50},
		{"admin deny unlimited", other, model.ChannelTypePrivate, levelTeamAdmin, true, -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := config.effectiveThreshold(tc.team, tc.channelType, tc.level, tc.deny); got != tc.want {
				t.Fatalf("got %d, want %d", got, tc.want)
			}
		})
	}
	if err := config.validateThresholds(); err != nil {
		t.Fatal(err)
	}
	if !config.autoUnfollow(other) {
		t.Fatal("automatic unfollow must default on")
	}
	disabled := false
	config.Teams[mentionTeamID] = typeLimits{AutoUnfollow: &disabled}
	if config.autoUnfollow(mentionTeamID) || !config.autoUnfollow(other) {
		t.Fatal("team automatic-unfollow override did not apply independently")
	}
}

func TestMentionThresholdValidation(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
		ok   bool
	}{
		{"defaults and equality", `{"defaults":{"require_lock":{"public":{"user":30}},"deny":{"public":{"user":30}}}}`, true},
		{"inverted", `{"defaults":{"require_lock":{"private":{"user":101}}}}`, false},
		{"unlimited before finite", `{"defaults":{"require_lock":{"private":{"user":-1}}}}`, false},
		{"invalid negative", `{"defaults":{"deny":{"public":{"user":-2}}}}`, false},
		{"unlimited both", `{"defaults":{"require_lock":{"private":{"user":-1}},"deny":{"private":{"user":-1}}}}`, true},
		{"team inherited inversion", `{"teams":{"` + mentionTeamID + `":{"deny":{"private":{"user":20}}}}}`, false},
		{"bad team", `{"teams":{"bad":{}}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config := &configuration{MentionLimits_OnOffBool: true, MentionLimits_Config: json.RawMessage(tc.raw)}
			err := config.parseMentions()
			if (err == nil) != tc.ok {
				t.Fatalf("parse error = %v, want valid=%t", err, tc.ok)
			}
		})
	}
}

func TestMentionThresholdBoundaries(t *testing.T) {
	config := mentionLimitsConfig{}
	for _, tc := range []struct {
		name        string
		channelType model.ChannelType
		level       mentionLevel
		members     int64
		want        mentionAction
	}{
		{"private at require-lock", model.ChannelTypePrivate, levelUser, 30, mentionAllow},
		{"private above require-lock", model.ChannelTypePrivate, levelUser, 31, mentionLock},
		{"private at deny", model.ChannelTypePrivate, levelUser, 100, mentionLock},
		{"private above deny", model.ChannelTypePrivate, levelUser, 101, mentionReject},
		{"public equal thresholds", model.ChannelTypeOpen, levelUser, 30, mentionAllow},
		{"public above equal thresholds", model.ChannelTypeOpen, levelUser, 31, mentionReject},
		{"admin at require-lock", model.ChannelTypeOpen, levelChannelAdmin, 100, mentionAllow},
		{"admin above require-lock", model.ChannelTypeOpen, levelChannelAdmin, 101, mentionLock},
		{"system admin unlimited", model.ChannelTypePrivate, levelSystemAdmin, 100000, mentionAllow},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := config.thresholdAction("", tc.channelType, tc.level, tc.members); got != tc.want {
				t.Fatalf("got action %v, want %v", got, tc.want)
			}
		})
	}
}

func TestThresholdMentionPolicy(t *testing.T) {
	api := newMentionAPI(model.ChannelTypePrivate, 31)
	config := &configuration{MentionLimits_OnOffBool: true}
	p := newMentionPlugin(api, config)
	post := mentionPost(model.NewId(), "@here update")
	if got := p.evaluateThresholdMentions(post, config); got.Action != mentionLock || got.MemberCount != 31 || got.TeamID != mentionTeamID {
		t.Fatalf("private intermediate range: %+v", got)
	}
	api.members = 101
	if got := p.evaluateThresholdMentions(post, config); got.Action != mentionReject {
		t.Fatalf("private deny range: %+v", got)
	}
	api.sysAdmins[post.UserId] = true
	if got := p.evaluateThresholdMentions(post, config); got.Action != mentionAllow {
		t.Fatalf("system admin must be unlimited: %+v", got)
	}
	api.channel.Type = model.ChannelTypeDirect
	if got := p.evaluateThresholdMentions(post, config); got.Action != mentionAllow {
		t.Fatalf("direct messages must not be restricted: %+v", got)
	}
}

func TestDeniedMentionNoticeNamesOnlyUsedMentions(t *testing.T) {
	for _, tc := range []struct {
		name, message, mentions string
	}{
		{"channel", "@channel", "@channel"},
		{"all", "@ALL", "@all"},
		{"here", "@here", "@here"},
		{"two mentions", "@here @all @all", "@all and @here"},
		{"three mentions", "@here @channel @all", "@channel, @all and @here"},
		{"ignore code and partial mentions", "`@channel` @all-hands @here", "@here"},
		{"ignore code blocks", "```\n@channel @all\n```\n@here", "@here"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := newMentionAPI(model.ChannelTypePrivate, 101)
			p := newMentionPlugin(api, &configuration{MentionLimits_OnOffBool: true})
			post := mentionPost(model.NewId(), tc.message)
			want := "Your message was not sent: You are not allowed to use " + tc.mentions + " in a channel this large."
			for _, edit := range []bool{false, true} {
				var reason string
				before := len(api.ephemeral)
				if edit {
					_, reason = p.MessageWillBeUpdated(nil, post, post.Clone())
				} else {
					_, reason = p.MessageWillBePosted(nil, post)
				}
				if reason != want || len(api.ephemeral) != before+1 || api.ephemeral[before].Message != want {
					t.Errorf("edit=%t: got %q, want %q", edit, reason, want)
				}
			}
		})
	}
}

func TestReportingChannelsSkipMentionLimits(t *testing.T) {
	api := newMentionAPI(model.ChannelTypePrivate, 101)
	config := &configuration{
		ErrorChannelID: mentionChannelID, AuditChannelID: model.NewId(),
		MentionLimits_OnOffBool: true,
	}
	p := newMentionPlugin(api, config)
	post := mentionPost(model.NewId(), "@channel")
	for _, hook := range []struct {
		name string
		call func() (*model.Post, string)
	}{
		{"create", func() (*model.Post, string) { return p.MessageWillBePosted(nil, post) }},
		{"edit", func() (*model.Post, string) { return p.MessageWillBeUpdated(nil, post, post.Clone()) }},
	} {
		t.Run(hook.name, func(t *testing.T) {
			result, reason := hook.call()
			if result != post || reason != "" || len(api.ephemeral) != 0 {
				t.Fatalf("reporting-channel post was moderated: result=%+v reason=%q notices=%v", result, reason, api.ephemeral)
			}
		})
	}
}

func TestMentionLockedThreadRespectsDenyLimits(t *testing.T) {
	api := newMentionAPI(model.ChannelTypePrivate, 31)
	config := &configuration{MentionLimits_OnOffBool: true, ThreadLockingEnabled: true, AtChannel_OnOffBool: true}
	p := newMentionPlugin(api, config)
	p.threadBot = model.Bot{UserId: "thread-bot"}
	api.reactions = []*model.Reaction{{PostId: mentionRootID, UserId: "thread-bot", EmojiName: threadMentionLockedEmoji}}
	for _, mention := range []string{"@channel", "@all", "@here"} {
		post := mentionPost(model.NewId(), mention+" update")
		post.RootId = mentionRootID
		for _, members := range []int64{31, 100} {
			api.members = members
			if got, reason := p.MessageWillBePosted(nil, post); got == nil || reason != "" {
				t.Errorf("%s in mention-locked thread at %d members: reason=%q", mention, members, reason)
			}
		}
		api.members = 101
		before := len(api.ephemeral)
		if _, reason := p.MessageWillBePosted(nil, post); reason != threadLockedReason {
			t.Errorf("%s denied reply must receive the standard locked-thread notice: %q", mention, reason)
		} else if len(api.ephemeral) != before+1 || api.ephemeral[before].Message != reason || api.ephemeral[before].UserId != p.threadBot.UserId {
			t.Errorf("%s denied reply did not notify the user", mention)
		}
		if _, reason := p.MessageWillBeUpdated(nil, post, post.Clone()); reason == "" {
			t.Errorf("%s edit above deny limit in mention-locked thread was allowed", mention)
		}
	}
	plain := mentionPost(model.NewId(), "reply without a mention")
	plain.RootId = mentionRootID
	before := len(api.ephemeral)
	if _, reason := p.MessageWillBePosted(nil, plain); reason != threadLockedReason {
		t.Errorf("denied user without a mention must receive the standard locked-thread notice: %q", reason)
	} else if len(api.ephemeral) != before+1 || api.ephemeral[before].UserId != p.threadBot.UserId {
		t.Error("locked-thread notice must come from the thread bot")
	}
	api.members = 31
	if _, reason := p.MessageWillBePosted(nil, plain); !strings.Contains(reason, "only accepts replies containing") || strings.Contains(reason, "you cannot use") {
		t.Errorf("allowed user without a mention must receive the normal mention-lock notice: %q", reason)
	}
	api.members = 101
	admin := mentionPost(model.NewId(), "@channel")
	admin.RootId = mentionRootID
	api.channelAdmins[admin.UserId] = true
	if got, reason := p.MessageWillBePosted(nil, admin); got == nil || reason != "" {
		t.Errorf("channel admin with unlimited deny in mention-locked thread: reason=%q", reason)
	}
	root := mentionPost(model.NewId(), "@channel edited root")
	root.Id = mentionRootID
	if _, reason := p.MessageWillBeUpdated(nil, root, root.Clone()); reason == "" {
		t.Error("mention-locked root edit above deny limit was allowed")
	}
	api.members = 31
	if got, reason := p.MessageWillBeUpdated(nil, root, root.Clone()); got == nil || reason != "" {
		t.Errorf("intermediate mention-locked root edit: reason=%q", reason)
	}
	api.channel.Type = model.ChannelTypeOpen
	publicPost := mentionPost(model.NewId(), "@channel")
	publicPost.RootId = mentionRootID
	if _, reason := p.MessageWillBePosted(nil, publicPost); reason == "" {
		t.Error("public channel deny limit was bypassed")
	}
	api.channel.Type = model.ChannelTypePrivate
	post := mentionPost(model.NewId(), "@channel")
	post.RootId = mentionRootID
	api.reactions = append(api.reactions, &model.Reaction{PostId: mentionRootID, UserId: "thread-bot", EmojiName: threadLockedEmoji})
	if got, reason := p.MessageWillBePosted(nil, post); got != nil || reason == "" {
		t.Fatal("full lock must take precedence")
	}
	api.reactions = []*model.Reaction{{PostId: mentionRootID, UserId: "other", EmojiName: threadMentionLockedEmoji}}
	if _, reason := p.MessageWillBePosted(nil, post); reason == "" {
		t.Fatal("a foreign marker must not grant an allowance")
	}
	api.reactions[0].UserId = "thread-bot"
	config.ThreadLockingEnabled = false
	if _, reason := p.MessageWillBePosted(nil, post); reason == "" {
		t.Fatal("disabled thread locking must not grant an allowance")
	}
}

func TestSuggestOnlyForThreadReplies(t *testing.T) {
	for _, inThread := range []bool{false, true} {
		for _, edit := range []bool{false, true} {
			for _, enabled := range []bool{false, true} {
				api := newMentionAPI(model.ChannelTypeOpen, 500)
				p := newMentionPlugin(api, &configuration{AtChannel_OnOffBool: enabled, MentionLimits_OnOffBool: true})
				post := mentionPost(model.NewId(), "@channel")
				if inThread {
					post.RootId = mentionRootID
				}
				var reason string
				if edit {
					_, reason = p.MessageWillBeUpdated(nil, post, nil)
				} else {
					_, reason = p.MessageWillBePosted(nil, post)
				}
				if reason == "" || strings.Contains(reason, "/at-channel") != (inThread && enabled) {
					t.Errorf("thread=%t edit=%t enabled=%t: unexpected rejection: %q", inThread, edit, enabled, reason)
				}
				if len(api.ephemeral) != 1 || api.ephemeral[0].Message != reason {
					t.Error("notification must match rejection")
				}
			}
		}
	}
}

func TestAtChannelCommand(t *testing.T) {
	user := model.NewId()
	run := func(config *configuration, command, root string) (*mentionTestAPI, string) {
		api := newMentionAPI(model.ChannelTypeOpen, 500)
		p := newMentionPlugin(api, config)
		response, err := p.ExecuteCommand(nil, &model.CommandArgs{Command: command, UserId: user, ChannelId: mentionChannelID, RootId: root})
		if err != nil {
			t.Fatal(err)
		}
		return api, response.Text
	}
	enabled := &configuration{AtChannel_OnOffBool: true}
	api, _ := run(enabled, "/at-channel first line\nsecond line", mentionRootID)
	want := "first line\nsecond line\n\nhttps://mattermost.example.test/fysik/pl/" + mentionRootID
	if len(api.created) != 1 || api.created[0].Message != want || api.created[0].UserId != user || api.created[0].RootId != "" {
		t.Fatalf("unexpected post: %+v", api.created)
	}
	for _, tc := range []struct {
		config        *configuration
		command, root string
	}{
		{&configuration{}, "/at-channel hi", mentionRootID},
		{enabled, "/at-channel hi", ""},
		{enabled, "/at-channel   ", mentionRootID},
	} {
		if api, _ := run(tc.config, tc.command, tc.root); len(api.created) != 0 {
			t.Error("invalid command must not post")
		}
	}
	limited := &configuration{AtChannel_OnOffBool: true, MentionLimits_OnOffBool: true}
	if api, text := run(limited, "/at-channel @channel hello", mentionRootID); len(api.created) != 0 || text == "" {
		t.Fatal("mentions must be subject to normal rules")
	}
	if api, _ := run(limited, "/at-channel hello", mentionRootID); len(api.created) != 1 {
		t.Fatal("text without mentions is posted")
	}
}
