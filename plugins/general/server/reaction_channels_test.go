package main

import (
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type reactionChannelTestAPI struct {
	plugin.API
	members   map[string]bool
	lookups   map[string]*model.AppError
	addErrors map[string]*model.AppError
	added     []string
	errors    []string
	posts     []*model.Post
}

func (a *reactionChannelTestAPI) GetChannelMember(channelID, userID string) (*model.ChannelMember, *model.AppError) {
	if err := a.lookups[channelID]; err != nil {
		return nil, err
	}
	if a.members[channelID+":"+userID] {
		return &model.ChannelMember{ChannelId: channelID, UserId: userID}, nil
	}
	return nil, model.NewAppError("membership", "not_found", nil, "", http.StatusNotFound)
}

func (a *reactionChannelTestAPI) AddChannelMember(channelID, userID string) (*model.ChannelMember, *model.AppError) {
	a.added = append(a.added, channelID+":"+userID)
	if err := a.addErrors[channelID]; err != nil {
		return nil, err
	}
	a.members[channelID+":"+userID] = true
	return &model.ChannelMember{ChannelId: channelID, UserId: userID}, nil
}

func (a *reactionChannelTestAPI) LogError(message string, _ ...any) {
	a.errors = append(a.errors, message)
}

func (a *reactionChannelTestAPI) CreatePost(post *model.Post) (*model.Post, *model.AppError) {
	a.posts = append(a.posts, post)
	return post, nil
}

func TestReactionChannelRules(t *testing.T) {
	api := &reactionChannelTestAPI{members: map[string]bool{"existing:user": true}}
	config := &configuration{ReactionChannelsEnabled: true, ReactionChannels: []reactionChannelRule{
		{PostID: "post", Emojis: []string{"wave", "smile"}, ChannelIDs: []string{"one", "existing", "two"}},
		{PostID: "post", Emojis: []string{"wave"}, ChannelIDs: []string{"one", "three"}},
		{PostID: "post", Emojis: []string{"heart"}, ChannelIDs: []string{"four"}},
		{PostID: "other", Emojis: []string{"wave"}, ChannelIDs: []string{"five"}},
	}}
	p := &Plugin{configuration: config}
	p.SetAPI(api)
	p.ReactionHasBeenAdded(nil, nil)
	p.ReactionHasBeenAdded(nil, &model.Reaction{PostId: "post", EmojiName: "unknown", UserId: "user"})
	p.ReactionHasBeenAdded(nil, &model.Reaction{PostId: "post", EmojiName: "wave", UserId: "user"})
	p.ReactionHasBeenAdded(nil, &model.Reaction{PostId: "post", EmojiName: "wave", UserId: "user"})
	p.ReactionHasBeenAdded(nil, &model.Reaction{PostId: "post", EmojiName: "heart", UserId: "user"})
	p.ReactionHasBeenAdded(nil, &model.Reaction{PostId: "other", EmojiName: "wave", UserId: "user"})
	p.ReactionHasBeenAdded(nil, &model.Reaction{PostId: "post", EmojiName: "smile", UserId: "second"})
	if want := []string{"one:user", "two:user", "three:user", "four:user", "five:user", "one:second", "existing:second", "two:second"}; !reflect.DeepEqual(api.added, want) {
		t.Fatalf("adds = %v, want %v", api.added, want)
	}
	config.ReactionChannelsEnabled = false
	p.ReactionHasBeenAdded(nil, &model.Reaction{PostId: "post", EmojiName: "wave", UserId: "other"})
	if len(api.added) != 8 {
		t.Fatalf("disabled feature added a member: %v", api.added)
	}
}

func TestReactionChannelJoinAudit(t *testing.T) {
	api := &reactionChannelTestAPI{members: map[string]bool{}}
	p := &Plugin{configuration: &configuration{
		ReactionChannelsEnabled: true, AuditLevel: "all", AuditChannelID: "audit",
		ReactionChannels: []reactionChannelRule{{PostID: "post", Emojis: []string{"wave"}, ChannelIDs: []string{"channel"}}},
	}, pluginBot: model.Bot{UserId: "bot"}}
	p.SetAPI(api)
	p.ReactionHasBeenAdded(nil, &model.Reaction{PostId: "post", EmojiName: "wave", UserId: "user"})
	p.ReactionHasBeenAdded(nil, &model.Reaction{PostId: "post", EmojiName: "wave", UserId: "user"})
	if len(api.posts) != 1 || api.posts[0].ChannelId != "audit" || !strings.Contains(api.posts[0].Message, "`user`") || !strings.Contains(api.posts[0].Message, "`channel`") || !strings.Contains(api.posts[0].Message, "`post`") {
		t.Fatalf("unexpected audits: %v", api.posts)
	}
}

func TestReactionChannelFailuresAreReportedAndOtherChannelsContinue(t *testing.T) {
	api := &reactionChannelTestAPI{
		members:   map[string]bool{},
		lookups:   map[string]*model.AppError{"lookup": model.NewAppError("lookup", "failed", nil, "sensitive detail", 503)},
		addErrors: map[string]*model.AppError{"add": model.NewAppError("add", "failed", nil, "sensitive detail", 403)},
	}
	p := &Plugin{configuration: &configuration{
		ReactionChannelsEnabled: true, ErrorChannelID: "errors",
		ReactionChannels: []reactionChannelRule{{PostID: "post", Emojis: []string{"wave"}, ChannelIDs: []string{"lookup", "add", "success"}}},
	}, pluginBot: model.Bot{UserId: "bot"}}
	p.SetAPI(api)
	p.ReactionHasBeenAdded(nil, &model.Reaction{PostId: "post", EmojiName: "wave", UserId: "user"})
	if want := []string{"add:user", "success:user"}; !reflect.DeepEqual(api.added, want) {
		t.Fatalf("adds = %v, want %v", api.added, want)
	}
	if len(api.errors) != 2 || len(api.posts) != 2 {
		t.Fatalf("errors = %v, posts = %v", api.errors, api.posts)
	}
	for i, post := range api.posts {
		if strings.Contains(post.Message, "sensitive detail") || !strings.Contains(post.Message, "entry: 1") || !strings.Contains(post.Message, "user_id: `user`") {
			t.Fatalf("report %d: %s", i, post.Message)
		}
	}
}

func TestPrepareReactionChannelRules(t *testing.T) {
	original := []string{"channel"}
	config := &configuration{ReactionChannelsEnabled: true, ReactionChannels: []reactionChannelRule{
		{PostID: " post ", Emojis: []string{":wave:", ":heart:"}, ChannelIDs: original},
	}}
	if err := prepareReactionChannelRules(config); err != nil {
		t.Fatal(err)
	}
	original[0] = "changed"
	rule := config.ReactionChannels[0]
	if rule.PostID != "post" || !reflect.DeepEqual(rule.Emojis, []string{"wave", "heart"}) || rule.ChannelIDs[0] != "channel" {
		t.Fatalf("unexpected normalized rule: %+v", rule)
	}
	for _, invalid := range []reactionChannelRule{
		{Emojis: []string{":wave:"}, ChannelIDs: []string{"channel"}},
		{PostID: "post", Emojis: []string{": :"}, ChannelIDs: []string{"channel"}},
		{PostID: "post", Emojis: []string{":wave:", ":two words:"}, ChannelIDs: []string{"channel"}},
		{PostID: "post", Emojis: []string{"wave"}, ChannelIDs: []string{"channel"}},
		{PostID: "post", Emojis: []string{":wave"}, ChannelIDs: []string{"channel"}},
		{PostID: "post", Emojis: []string{"wave:"}, ChannelIDs: []string{"channel"}},
		{PostID: "post", Emojis: []string{"::"}, ChannelIDs: []string{"channel"}},
		{PostID: "post", Emojis: []string{":two:parts:"}, ChannelIDs: []string{"channel"}},
		{PostID: "post", Emojis: []string{":wave:"}},
		{PostID: "post", Emojis: []string{":wave:"}, ChannelIDs: []string{""}},
	} {
		config.ReactionChannels = []reactionChannelRule{invalid}
		if err := prepareReactionChannelRules(config); err == nil {
			t.Fatalf("accepted invalid rule: %+v", invalid)
		}
	}
	config.ReactionChannelsEnabled = false
	if err := prepareReactionChannelRules(config); err != nil {
		t.Fatalf("disabled configuration rejected: %v", err)
	}
}
