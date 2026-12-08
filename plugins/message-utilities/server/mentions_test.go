package main

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/teamchannels"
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
	channel       *model.Channel
	members       int64
	bots          map[string]bool
	sysAdmins     map[string]bool
	teamAdmins    map[string]bool
	channelAdmins map[string]bool
	defaultIDs    []string
	defaultsFail  bool
	defaultsCalls int
	created       []*model.Post
	ephemeral     []*model.Post
	reactions     []*model.Reaction
	logged        int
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
	if permission.Id == model.PermissionCreatePost.Id {
		return true
	}
	return a.channelAdmins[id]
}
func (a *mentionTestAPI) SendEphemeralPost(_ string, post *model.Post) *model.Post {
	a.ephemeral = append(a.ephemeral, post)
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
	a.reactions = append(a.reactions, reaction)
	return reaction, nil
}
func (a *mentionTestAPI) PluginHTTP(*http.Request) *http.Response {
	a.defaultsCalls++
	if a.defaultsFail {
		return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: io.NopCloser(strings.NewReader(""))}
	}
	body, _ := json.Marshal(teamchannels.DefaultChannels{Version: teamchannels.Version, ChannelIDs: a.defaultIDs, Enabled: true})
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(string(body)))}
}

func intp(v int) *int { return &v }

func newMentionPlugin(api *mentionTestAPI, config *configuration) *Plugin {
	p := &Plugin{configuration: config}
	p.SetAPI(api)
	p.pluginBot = model.Bot{UserId: model.NewId()}
	return p
}

func mentionPost(user, message string) *model.Post {
	return &model.Post{UserId: user, ChannelId: mentionChannelID, Message: message}
}

func TestHasGlobalMention(t *testing.T) {
	for message, want := range map[string]bool{
		"@channel":                  true,
		"hej @ALL, läs detta":       true,
		"(@here)":                   true,
		"@channel.":                 true,
		"line\n@here":               true,
		"mail a@channel.com":        false,
		"@channeling":               false,
		"@channel.name":             false,
		"`@channel` inline":         false,
		"```\n@channel\n```":        false,
		"```\n@channel":             false,
		"see /@all":                 false,
		"no mention at all":         false,
		"`code` then @here":         true,
		"@all-hands":                false,
		"https://x.test/@channel/y": false,
	} {
		if got := hasGlobalMention(message); got != want {
			t.Errorf("%q: got %t, want %t", message, got, want)
		}
	}
}

func TestEffectiveLimits(t *testing.T) {
	other := model.NewId()
	config := mentionLimitsConfig{
		Defaults: typeLimits{Private: limitValues{User: intp(5)}},
		Teams:    map[string]typeLimits{mentionTeamID: {Public: limitValues{User: intp(50), TeamAdmin: intp(-1)}}},
	}
	for name, tc := range map[string]struct {
		team    string
		channel model.ChannelType
		level   mentionLevel
		want    int
	}{
		"builtin public user":         {other, model.ChannelTypeOpen, levelUser, 30},
		"builtin channel admin":       {other, model.ChannelTypeOpen, levelChannelAdmin, 100},
		"builtin sysadmin":            {other, model.ChannelTypeOpen, levelSystemAdmin, -1},
		"default private separate":    {other, model.ChannelTypePrivate, levelUser, 5},
		"private admin keeps builtin": {other, model.ChannelTypePrivate, levelChannelAdmin, 100},
		"team override public":        {mentionTeamID, model.ChannelTypeOpen, levelUser, 50},
		"team override unlimited":     {mentionTeamID, model.ChannelTypeOpen, levelTeamAdmin, -1},
		"team override not private":   {mentionTeamID, model.ChannelTypePrivate, levelUser, 5},
	} {
		if got := config.effectiveLimit(tc.team, tc.channel, tc.level); got != tc.want {
			t.Errorf("%s: got %d, want %d", name, got, tc.want)
		}
	}
}

func TestMentionLimits(t *testing.T) {
	user, channelAdmin, bot := model.NewId(), model.NewId(), model.NewId()
	run := func(channelType model.ChannelType, members int64, author, mode string) (mentionDecision, *mentionTestAPI) {
		api := newMentionAPI(channelType, members)
		api.channelAdmins[channelAdmin] = true
		api.bots[bot] = true
		config := &configuration{MentionLimits_OnOffBool: true}
		config.limits.Defaults.Mode = mode
		config.limits.Defaults.Private.User = intp(10)
		p := newMentionPlugin(api, config)
		return p.evaluateMentions(mentionPost(author, "@channel hi"), config), api
	}
	if d, _ := run(model.ChannelTypeOpen, 30, user, modeReject); d.Action != mentionAllow {
		t.Fatal("channel at the limit should be allowed")
	}
	if d, _ := run(model.ChannelTypeOpen, 31, user, modeReject); d.Action != mentionReject || !strings.Contains(d.Reason, "public") || strings.Contains(d.Reason, "31") || strings.Contains(d.Reason, "30") {
		t.Fatalf("large public channel should reject without exposing counts: %+v", d)
	}
	if d, _ := run(model.ChannelTypePrivate, 11, user, modeReject); d.Action != mentionReject || !strings.Contains(d.Reason, "private") || strings.Contains(d.Reason, "11") || strings.Contains(d.Reason, "10") {
		t.Fatalf("private limit should apply without exposing counts: %+v", d)
	}
	if d, _ := run(model.ChannelTypeOpen, 11, user, modeReject); d.Action != mentionAllow {
		t.Fatal("private limit must not apply to public channels")
	}
	if d, _ := run(model.ChannelTypeOpen, 100, channelAdmin, modeReject); d.Action != mentionAllow {
		t.Fatal("channel admin limit is 100")
	}
	if d, _ := run(model.ChannelTypeOpen, 101, channelAdmin, modeReject); d.Action != mentionReject {
		t.Fatal("channel admin over limit should be rejected")
	}
	if d, _ := run(model.ChannelTypeOpen, 5000, bot, modeReject); d.Action != mentionAllow {
		t.Fatal("bots are always allowed")
	}
	if d, _ := run(model.ChannelTypeDirect, 2, user, modeReject); d.Action != mentionAllow {
		t.Fatal("direct messages are not limited")
	}
	if d, _ := run(model.ChannelTypeOpen, 500, user, modeLock); d.Action != mentionReject {
		t.Fatal("lock mode falls back to reject when thread locking is unavailable")
	}
}

func TestSuggestOnlyForThreadReplies(t *testing.T) {
	for _, layer := range []string{"override", "limit"} {
		for _, inThread := range []bool{false, true} {
			for _, edit := range []bool{false, true} {
				api := newMentionAPI(model.ChannelTypeOpen, 500)
				config := &configuration{}
				if layer == "override" {
					config.MentionOverrides_OnOffBool = true
					config.overrides = []mentionOverrideEntry{{TeamID: mentionTeamID, ChannelIDs: []string{mentionChannelID}, Mode: modeSuggest}}
				} else {
					config.MentionLimits_OnOffBool = true
					config.limits.Defaults.Mode = modeSuggest
				}
				p := newMentionPlugin(api, config)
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
				if reason == "" || strings.Contains(reason, "/at-channel") != inThread {
					t.Errorf("layer=%s thread=%t edit=%t: unexpected rejection: %q", layer, inThread, edit, reason)
				}
				if len(api.ephemeral) != 1 || api.ephemeral[0].Message != reason {
					t.Errorf("layer=%s thread=%t edit=%t: notification must match rejection", layer, inThread, edit)
				}
			}
		}
	}
}

func TestMentionOverrides(t *testing.T) {
	defaultChannel := mentionChannelID
	teamAdmin := model.NewId()
	user := model.NewId()
	setup := func(entry mentionOverrideEntry, mutate func(*mentionTestAPI)) (*Plugin, *mentionTestAPI, *configuration) {
		api := newMentionAPI(model.ChannelTypeOpen, 5)
		api.teamAdmins[teamAdmin] = true
		api.defaultIDs = []string{defaultChannel}
		if mutate != nil {
			mutate(api)
		}
		entry.TeamID = mentionTeamID
		config := &configuration{MentionOverrides_OnOffBool: true, overrides: []mentionOverrideEntry{entry}}
		return newMentionPlugin(api, config), api, config
	}
	p, _, config := setup(mentionOverrideEntry{ChannelIDs: []string{mentionChannelID}}, nil)
	if p.evaluateMentions(mentionPost(user, "@here"), config).Action != mentionReject {
		t.Fatal("listed channel should block even a tiny channel")
	}
	p, _, config = setup(mentionOverrideEntry{ChannelIDs: []string{mentionChannelID}, Exempt: exemptTeamAdmin}, nil)
	if p.evaluateMentions(mentionPost(teamAdmin, "@here"), config).Action != mentionAllow || p.evaluateMentions(mentionPost(user, "@here"), config).Action != mentionReject {
		t.Fatal("per-team exemption should only cover the selected level and above")
	}
	p, api, config := setup(mentionOverrideEntry{IncludeDefaults: true}, nil)
	if p.evaluateMentions(mentionPost(user, "@all"), config).Action != mentionReject {
		t.Fatal("default channels should be blocked when included")
	}
	p.evaluateMentions(mentionPost(user, "@all"), config)
	if api.defaultsCalls != 1 {
		t.Fatalf("default channels should be cached, got %d calls", api.defaultsCalls)
	}
	p, _, config = setup(mentionOverrideEntry{}, nil)
	if p.evaluateMentions(mentionPost(user, "@all"), config).Action != mentionAllow {
		t.Fatal("defaults are not blocked unless included")
	}
	p, api, config = setup(mentionOverrideEntry{IncludeDefaults: true}, func(a *mentionTestAPI) { a.defaultsFail = true })
	if d := p.evaluateMentions(mentionPost(user, "@all"), config); d.Action != mentionReject || api.logged == 0 {
		t.Fatalf("an unavailable defaults lookup should fail closed and be reported: %+v", d)
	}
	p, _, config = setup(mentionOverrideEntry{ChannelIDs: []string{mentionChannelID}}, nil)
	config.overrides[0].TeamID = model.NewId()
	if p.evaluateMentions(mentionPost(user, "@all"), config).Action != mentionAllow {
		t.Fatal("other teams are unaffected")
	}
}

func TestOverridePrecedesLimitsAndLockMode(t *testing.T) {
	user := model.NewId()
	api := newMentionAPI(model.ChannelTypeOpen, 500)
	config := &configuration{
		MentionOverrides_OnOffBool: true, MentionLimits_OnOffBool: true,
		ThreadLockingEnabled: true, overrides: []mentionOverrideEntry{{TeamID: mentionTeamID, ChannelIDs: []string{mentionChannelID}, Mode: modeLock}},
	}
	p := newMentionPlugin(api, config)
	p.threadBot = model.Bot{UserId: model.NewId()}
	post := mentionPost(user, "@channel")
	post.Id = mentionRootID
	if d := p.evaluateMentions(post, config); d.Action != mentionLock || d.Layer != "override" {
		t.Fatalf("override should win and lock: %+v", d)
	}
	if reason, rejected := p.rejectMention(post, config); rejected || reason != "" {
		t.Fatal("locking posts are not rejected")
	}
	p.lockMentionThread(post, config)
	if len(api.reactions) != 1 || api.reactions[0].PostId != mentionRootID || api.reactions[0].EmojiName != threadLockedEmoji {
		t.Fatalf("thread should be locked once: %+v", api.reactions)
	}
	if len(api.ephemeral) != 1 {
		t.Fatal("author should be told the thread was locked")
	}
}

func TestLockNotificationExplainsPostedMessage(t *testing.T) {
	for _, layer := range []string{"override", "limit"} {
		t.Run(layer, func(t *testing.T) {
			api := newMentionAPI(model.ChannelTypeOpen, 500)
			config := &configuration{ThreadLockingEnabled: true}
			if layer == "override" {
				config.MentionOverrides_OnOffBool = true
				config.overrides = []mentionOverrideEntry{{TeamID: mentionTeamID, ChannelIDs: []string{mentionChannelID}, Mode: modeLock}}
			} else {
				config.MentionLimits_OnOffBool = true
				config.limits.Defaults.Mode = modeLock
			}
			p := newMentionPlugin(api, config)
			p.threadBot = model.Bot{UserId: model.NewId()}
			post := mentionPost(model.NewId(), "@channel")
			post.Id = mentionRootID
			p.lockMentionThread(post, config)
			if len(api.ephemeral) != 1 {
				t.Fatal("author should receive a lock notification")
			}
			message := api.ephemeral[0].Message
			if !strings.Contains(message, "posted") || !strings.Contains(message, "locked") || !strings.Contains(message, "@channel") || strings.Contains(message, "can't use") {
				t.Fatalf("lock notification must explain that the post was accepted and the thread locked: %q", message)
			}
		})
	}
}

func TestMentionRulesIgnoreOtherPosts(t *testing.T) {
	api := newMentionAPI(model.ChannelTypeOpen, 500)
	config := &configuration{MentionLimits_OnOffBool: true}
	p := newMentionPlugin(api, config)
	if p.evaluateMentions(mentionPost(model.NewId(), "no mention"), config).Action != mentionAllow {
		t.Fatal("posts without global mentions are allowed")
	}
	system := mentionPost(model.NewId(), "@channel")
	system.Type = model.PostTypeJoinChannel
	if p.evaluateMentions(system, config).Action != mentionAllow {
		t.Fatal("system posts are allowed")
	}
	off := &configuration{}
	if p.evaluateMentions(mentionPost(model.NewId(), "@channel"), off).Action != mentionAllow {
		t.Fatal("disabled features allow everything")
	}
}

func TestFilterPostRejectsAndNotifies(t *testing.T) {
	user := model.NewId()
	api := newMentionAPI(model.ChannelTypeOpen, 500)
	config := &configuration{MentionLimits_OnOffBool: true}
	p := newMentionPlugin(api, config)
	post := mentionPost(user, "@everyone @channel")
	if _, reason := p.FilterPost(post); reason == "" || len(api.ephemeral) != 1 {
		t.Fatal("restricted mention must be rejected with an explanation")
	}
	if strings.Contains(api.ephemeral[0].Message, "@everyone") {
		t.Fatal("explanations must not quote the message")
	}
}

func TestParseMentionConfiguration(t *testing.T) {
	config := &configuration{
		MentionLimits_OnOffBool:    true,
		MentionLimits_Config:       json.RawMessage(`{"defaults":{"public":{"user":10},"private":{"sys_admin":-1}},"teams":{"` + mentionTeamID + `":{"private":{"user":3}}}}`),
		MentionOverrides_OnOffBool: true,
		MentionOverrides_Config:    json.RawMessage(`[{"team_id":"` + mentionTeamID + `","include_default_channels":true,"channel_ids":["` + mentionChannelID + `"],"exempt":"team_admin"}]`),
	}
	if err := config.parseMentions(); err != nil {
		t.Fatal(err)
	}
	if got := config.limits.effectiveLimit(mentionTeamID, model.ChannelTypePrivate, levelUser); got != 3 {
		t.Fatalf("team private override: %d", got)
	}
	if level, ok := config.overrides[0].exemptLevel(); !ok || level != levelTeamAdmin {
		t.Fatal("exempt level not parsed")
	}
	config.MentionOverrides_Config = json.RawMessage(`"oops"`)
	if config.parseMentions() == nil {
		t.Fatal("malformed enabled configuration must be rejected")
	}
	config.MentionOverrides_OnOffBool = false
	if err := config.parseMentions(); err != nil || config.overrides != nil {
		t.Fatalf("disabled features ignore malformed configuration: %v", err)
	}
	config.MentionOverrides_OnOffBool = true
	config.MentionOverrides_Config = json.RawMessage(`[{"team_id":"bad"}]`)
	if config.parseMentions() == nil {
		t.Fatal("invalid team IDs must be rejected")
	}
}

func TestMentionOverrideSelectionPrecedence(t *testing.T) {
	user, admin := model.NewId(), model.NewId()
	api := newMentionAPI(model.ChannelTypeOpen, 500)
	api.defaultIDs = []string{mentionChannelID}
	api.teamAdmins[admin] = true
	config := &configuration{
		MentionOverrides_OnOffBool: true, MentionLimits_OnOffBool: true,
		overrides: []mentionOverrideEntry{
			{TeamID: mentionTeamID, IncludeDefaults: true, Mode: modeReject},
			{TeamID: mentionTeamID, ChannelIDs: []string{mentionChannelID}, Mode: modeAllow},
		},
	}
	p := newMentionPlugin(api, config)
	post := mentionPost(user, "@channel")
	if d := p.evaluateMentions(post, config); d.Action != mentionAllow || api.defaultsCalls != 0 {
		t.Fatalf("explicit allow must override defaults and size limits without a lookup: %+v", d)
	}
	api.defaultsFail = true
	if d := p.evaluateMentions(post, config); d.Action != mentionAllow || api.defaultsCalls != 0 {
		t.Fatalf("explicit selection must not depend on default-channel availability: %+v", d)
	}
	api.defaultsFail = false
	config.overrides[0].Mode = modeAllow
	config.overrides[1].Mode = modeReject
	config.overrides[1].Exempt = exemptTeamAdmin
	if d := p.evaluateMentions(mentionPost(admin, "@channel"), config); d.Action != mentionAllow {
		t.Fatalf("exempt roles bypass size limits: %+v", d)
	}
	if d := p.evaluateMentions(post, config); d.Action != mentionReject || d.Layer != "override" {
		t.Fatalf("non-exempt user should be rejected: %+v", d)
	}
	config.overrides[0].Mode = modeReject
	config.overrides[1].ChannelIDs = nil
	if d := p.evaluateMentions(post, config); d.Action != mentionReject || d.Layer != "override" || api.defaultsCalls != 1 {
		t.Fatalf("default selection should apply: %+v", d)
	}
	api.defaultIDs = []string{}
	p.defaultChannels.expires = p.defaultChannels.expires.Add(-2 * defaultChannelsTTL)
	if d := p.evaluateMentions(post, config); d.Action != mentionReject || d.Layer != "limit" {
		t.Fatalf("unselected channels should use size limits: %+v", d)
	}
}

func TestMentionOverrideConfigurationValidation(t *testing.T) {
	team := mentionTeamID
	channel := mentionChannelID
	valid := `[{"team_id":"` + team + `","include_default_channels":true},{"team_id":"` + model.NewId() + `","include_default_channels":true},{"team_id":"` + team + `","channel_ids":["` + channel + `"],"mode":"allow"}]`
	if err := (&configuration{MentionOverrides_OnOffBool: true, MentionOverrides_Config: json.RawMessage(valid)}).parseMentions(); err != nil {
		t.Fatalf("multiple selections per team must be accepted: %v", err)
	}
	for name, raw := range map[string]string{
		"duplicate channel":          `[{"team_id":"` + team + `","channel_ids":["` + channel + `"]},{"team_id":"` + team + `","channel_ids":["` + channel + `"]}]`,
		"default in later selection": `[{"team_id":"` + team + `"},{"team_id":"` + team + `","include_default_channels":true}]`,
		"invalid channel":            `[{"team_id":"` + team + `","channel_ids":["bad"]}]`,
		"invalid mode":               `[{"team_id":"` + team + `","mode":"unknown"}]`,
	} {
		t.Run(name, func(t *testing.T) {
			config := &configuration{MentionOverrides_OnOffBool: true, MentionOverrides_Config: json.RawMessage(raw)}
			if err := config.parseMentions(); err == nil {
				t.Fatal("invalid configuration must be rejected")
			}
		})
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
	api, _ := run(enabled, "/at-channel first line\nsecond line with `code` and more text", mentionRootID)
	if len(api.created) != 1 {
		t.Fatalf("expected one post, got %d", len(api.created))
	}
	want := "first line\nsecond line with `code` and more text\n\nhttps://mattermost.example.test/fysik/pl/" + mentionRootID
	if post := api.created[0]; post.Message != want || post.UserId != user || post.ChannelId != mentionChannelID || post.RootId != "" {
		t.Fatalf("unexpected post: %+v", post)
	}
	for name, tc := range map[string]struct {
		config        *configuration
		command, root string
	}{
		"disabled":  {&configuration{}, "/at-channel hi", mentionRootID},
		"no thread": {enabled, "/at-channel hi", ""},
		"no text":   {enabled, "/at-channel   ", mentionRootID},
	} {
		if api, _ := run(tc.config, tc.command, tc.root); len(api.created) != 0 {
			t.Errorf("%s: must not post", name)
		}
	}
	limited := &configuration{AtChannel_OnOffBool: true, MentionLimits_OnOffBool: true}
	if api, text := run(limited, "/at-channel @channel hello", mentionRootID); len(api.created) != 0 || text == "" {
		t.Fatal("mentions in the text are subject to the normal rules")
	}
	if api, _ := run(limited, "/at-channel hello", mentionRootID); len(api.created) != 1 {
		t.Fatal("text without mentions is posted")
	}
}

func TestLimitModesArePerConfiguration(t *testing.T) {
	user := model.NewId()
	other := model.NewId()
	api := newMentionAPI(model.ChannelTypeOpen, 500)
	config := &configuration{MentionLimits_OnOffBool: true}
	config.limits = mentionLimitsConfig{
		Defaults: typeLimits{Mode: modeSuggest},
		Teams:    map[string]typeLimits{mentionTeamID: {Mode: modeReject}, other: {}},
	}
	if got := config.limits.limitsMode(mentionTeamID); got != modeReject {
		t.Fatalf("team override mode: %q", got)
	}
	if got := config.limits.limitsMode(other); got != modeSuggest {
		t.Fatalf("empty team mode must inherit: %q", got)
	}
	p := newMentionPlugin(api, config)
	post := mentionPost(user, "@channel")
	post.RootId = mentionRootID
	if d := p.evaluateMentions(post, config); strings.Contains(d.Reason, "/at-channel") {
		t.Fatal("team override should not suggest /at-channel")
	}
	delete(config.limits.Teams, mentionTeamID)
	if d := p.evaluateMentions(post, config); !strings.Contains(d.Reason, "/at-channel") {
		t.Fatal("defaults should suggest /at-channel")
	}
}
