package channelselector

import (
	"net/http"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type notificationFreeTestAPI struct {
	plugin.API
	values      map[string][]byte
	members     model.ChannelMembers
	users       map[string]*model.User
	updates     map[string]map[string]string
	fail        string
	failIndex   bool
	updateCalls map[string]int
	channelName string
	auditErr    *model.AppError
	posts       []*model.Post
	logs        []string
	stateSaves  int
	listings    int
	// leftUsers makes updates fail as if the user had already left the channel.
	leftUsers map[string]bool
}

func (a *notificationFreeTestAPI) KVGet(key string) ([]byte, *model.AppError) {
	return a.values[key], nil
}
func (a *notificationFreeTestAPI) KVSet(key string, value []byte) *model.AppError {
	if key == indexKey && a.failIndex {
		return &model.AppError{StatusCode: http.StatusInternalServerError}
	}
	if strings.HasPrefix(key, channelPrefix) {
		a.stateSaves++
	}
	a.values[key] = append([]byte(nil), value...)
	return nil
}
func (a *notificationFreeTestAPI) KVDelete(key string) *model.AppError {
	delete(a.values, key)
	return nil
}
func (a *notificationFreeTestAPI) KVList(page, perPage int) ([]string, *model.AppError) {
	keys := make([]string, 0, len(a.values))
	for key := range a.values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	start := page * perPage
	if start >= len(keys) {
		return nil, nil
	}
	end := start + perPage
	if end > len(keys) {
		end = len(keys)
	}
	return keys[start:end], nil
}
func (a *notificationFreeTestAPI) GetChannel(id string) (*model.Channel, *model.AppError) {
	return &model.Channel{Id: id, Name: "general", Type: model.ChannelTypeOpen}, nil
}
func (a *notificationFreeTestAPI) GetTeamsForUser(string) ([]*model.Team, *model.AppError) {
	return []*model.Team{{Id: "team"}}, nil
}
func (a *notificationFreeTestAPI) GetChannelsForTeamForUser(_, _ string, _ bool) ([]*model.Channel, *model.AppError) {
	name := a.channelName
	if name == "" {
		name = "general"
	}
	return []*model.Channel{{Id: "channel", Name: name, Type: model.ChannelTypeOpen}}, nil
}
func (a *notificationFreeTestAPI) GetChannelMembersForUser(_, _ string, page, _ int) ([]*model.ChannelMember, *model.AppError) {
	if page > 0 {
		return nil, nil
	}
	member := a.members[0]
	member.ChannelId = "channel"
	return []*model.ChannelMember{&member}, nil
}
func (a *notificationFreeTestAPI) GetChannelMembers(_ string, page, _ int) (model.ChannelMembers, *model.AppError) {
	a.listings++
	if page > 0 {
		return nil, nil
	}
	return append(model.ChannelMembers(nil), a.members...), nil
}
func (a *notificationFreeTestAPI) GetChannelMember(_, id string) (*model.ChannelMember, *model.AppError) {
	for _, member := range a.members {
		if member.UserId == id {
			return &member, nil
		}
	}
	return nil, &model.AppError{StatusCode: http.StatusNotFound}
}
func (a *notificationFreeTestAPI) GetUser(id string) (*model.User, *model.AppError) {
	if user := a.users[id]; user != nil {
		return user, nil
	}
	return nil, &model.AppError{StatusCode: http.StatusNotFound}
}
func (a *notificationFreeTestAPI) UpdateChannelMemberNotifications(_, id string, props map[string]string) (*model.ChannelMember, *model.AppError) {
	a.updateCalls[id]++
	if a.fail == id {
		return nil, &model.AppError{StatusCode: http.StatusInternalServerError}
	}
	if a.leftUsers[id] {
		return nil, &model.AppError{StatusCode: http.StatusNotFound}
	}
	a.updates[id] = props
	return &model.ChannelMember{UserId: id}, nil
}
func (a *notificationFreeTestAPI) CreatePost(post *model.Post) (*model.Post, *model.AppError) {
	if post.ChannelId == "audit" && a.auditErr != nil {
		return nil, a.auditErr
	}
	a.posts = append(a.posts, post)
	return post, nil
}
func (a *notificationFreeTestAPI) LogError(message string, _ ...any) {
	a.logs = append(a.logs, message)
}

func notificationFreeTestPlugin() (*Feature, *notificationFreeTestAPI, *model.Channel) {
	api := &notificationFreeTestAPI{
		values: make(map[string][]byte),
		members: model.ChannelMembers{
			{UserId: "selector"},
			{UserId: "alice"},
			{UserId: "another-bot"},
		},
		users: map[string]*model.User{
			"alice":       {Id: "alice"},
			"bob":         {Id: "bob"},
			"another-bot": {Id: "another-bot", IsBot: true},
		},
		updates:     make(map[string]map[string]string),
		updateCalls: make(map[string]int),
	}
	p := newTestFeature(api, Config{Enabled: true, IncludeTownSquare: true}, "selector", "reporter")
	return p, api, &model.Channel{Id: "channel", Name: "general"}
}

func TestNotificationFreeRoleTransitionsAndJoins(t *testing.T) {
	p, api, channel := notificationFreeTestPlugin()
	if err := p.reconcileChannel(channel, true); err != nil {
		t.Fatal(err)
	}
	if len(api.updates) != 0 {
		t.Fatal("baseline changed existing members")
	}
	api.members[0].SchemeAdmin = true
	if err := p.reconcileChannel(channel, false); err != nil {
		t.Fatal(err)
	}
	wantMention := map[string]string{
		"desktop": "mention", "push": "mention", "desktop_threads": "all", "push_threads": "all",
	}
	if len(api.updates) != 1 || !reflect.DeepEqual(api.updates["alice"], wantMention) {
		t.Fatalf("admin gain updates: %#v", api.updates)
	}
	api.updates = make(map[string]map[string]string)
	api.members = append(api.members, model.ChannelMember{UserId: "bob"})
	if err := p.reconcileChannel(channel, false); err != nil {
		t.Fatal(err)
	}
	if len(api.updates) != 1 || !reflect.DeepEqual(api.updates["bob"], wantMention) {
		t.Fatalf("join updates: %#v", api.updates)
	}
	api.updates = make(map[string]map[string]string)
	api.members[0].SchemeAdmin = false
	if err := p.reconcileChannel(channel, false); err != nil {
		t.Fatal(err)
	}
	wantAll := map[string]string{"desktop": "all", "push": "all", "desktop_threads": "all", "push_threads": "all"}
	if len(api.updates) != 2 || !reflect.DeepEqual(api.updates["alice"], wantAll) || !reflect.DeepEqual(api.updates["bob"], wantAll) {
		t.Fatalf("admin loss updates: %#v", api.updates)
	}
}

func TestNotificationFreeRetryAndDisabledChannels(t *testing.T) {
	p, api, channel := notificationFreeTestPlugin()
	if err := p.reconcileChannel(channel, true); err != nil {
		t.Fatal(err)
	}

	api.members[0].SchemeAdmin = true
	api.fail = "alice"
	if err := p.reconcileChannel(channel, false); err != nil {
		t.Fatal(err)
	}

	api.fail = ""
	p.config.Enabled = false
	if err := p.reconcileChannel(channel, false); err != nil {
		t.Fatal(err)
	}
	if len(api.updates) != 0 {
		t.Fatal("disabled feature updated a member")
	}
	p.config.Enabled = true
	channel.Name = model.DefaultChannelName
	p.config.IncludeTownSquare = false
	if err := p.reconcileChannel(channel, false); err != nil {
		t.Fatal(err)
	}
	if len(api.updates) != 0 {
		t.Fatal("excluded town-square updated a member")
	}
	p.config.IncludeTownSquare = true
	if err := p.reconcileChannel(channel, false); err != nil {
		t.Fatal(err)
	}
	if _, ok := api.updates["alice"]; !ok {
		t.Fatal("failed member update was not retried")
	}
}

func TestNotificationFreeReconcilesAfterRestart(t *testing.T) {
	p, api, _ := notificationFreeTestPlugin()
	if err := p.reconcile(); err != nil {
		t.Fatal(err)
	}
	api.members[0].SchemeAdmin = true
	api.members = append(api.members, model.ChannelMember{UserId: "bob"})
	restarted := &Feature{
		botID: "selector", definition: testDefinition(),
		config: Config{Enabled: true, IncludeTownSquare: true},
	}
	restarted.api = api
	if err := restarted.reconcile(); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"desktop": "mention", "push": "mention", "desktop_threads": "all", "push_threads": "all",
	}
	if len(api.updates) != 2 || !reflect.DeepEqual(api.updates["alice"], want) || !reflect.DeepEqual(api.updates["bob"], want) {
		t.Fatalf("restart updates: %#v", api.updates)
	}
}

func TestNotificationFreeJoinWithoutAdmin(t *testing.T) {
	p, api, channel := notificationFreeTestPlugin()
	if err := p.reconcileChannel(channel, true); err != nil {
		t.Fatal(err)
	}

	api.members = append(api.members, model.ChannelMember{UserId: "bob"})
	if err := p.reconcileChannel(channel, false); err != nil {
		t.Fatal(err)
	}
	if len(api.updates) != 0 {
		t.Fatalf("non-admin bot caused updates: %#v", api.updates)
	}
}

func TestNotificationFreeJoinDuringInitialBaseline(t *testing.T) {
	p, api, channel := notificationFreeTestPlugin()
	api.members[0].SchemeAdmin = true
	if err := p.recordMembership("join", channel.Id, "bob"); err != nil {
		t.Fatal(err)
	}
	api.members = append(api.members, model.ChannelMember{UserId: "bob"})
	role := true
	if err := p.reconcileChannelWithInitialRole(channel, true, &role); err != nil {
		t.Fatal(err)
	}
	if err := p.processEvents(); err != nil {
		t.Fatal(err)
	}
	if len(api.updates) != 2 || api.updates["alice"]["desktop"] != "mention" || api.updates["bob"]["desktop"] != "mention" {
		t.Fatalf("baseline join updates: %#v", api.updates)
	}
	api.updates = make(map[string]map[string]string)
	api.values[indexKey] = []byte("{}")
	if err := p.recordMembership("join", channel.Id, "bob"); err != nil {
		t.Fatal(err)
	}
	if err := p.processEvents(); err != nil {
		t.Fatal(err)
	}
	if len(api.updates) != 0 {
		t.Fatalf("already reconciled join was repeated: %#v", api.updates)
	}
}
