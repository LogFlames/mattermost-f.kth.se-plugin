package main

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type joinLeaveActionAPI struct {
	plugin.API
	member       *model.ChannelMember
	memberErr    *model.AppError
	roleErr      *model.AppError
	scanErr      *model.AppError
	deleteErr    *model.AppError
	pages        []*model.PostList
	scanCalls    int
	cursors      []string
	roleCalls    int
	roles        string
	deleted      []string
	reports      []*model.Post
	onDelete     func()
	actionCalled chan struct{}
}

func (a *joinLeaveActionAPI) LogError(string, ...any) {}
func (a *joinLeaveActionAPI) GetChannelMember(string, string) (*model.ChannelMember, *model.AppError) {
	return a.member, a.memberErr
}
func (a *joinLeaveActionAPI) UpdateChannelMemberRoles(_, _, roles string) (*model.ChannelMember, *model.AppError) {
	a.roleCalls++
	a.roles = roles
	if a.actionCalled != nil {
		close(a.actionCalled)
	}
	if a.roleErr != nil {
		return nil, a.roleErr
	}
	member := *a.member
	member.SchemeAdmin = true
	return &member, nil
}
func (a *joinLeaveActionAPI) GetPostsForChannel(_ string, _, _ int) (*model.PostList, *model.AppError) {
	return a.nextPage()
}
func (a *joinLeaveActionAPI) GetPostsBefore(_, before string, _, _ int) (*model.PostList, *model.AppError) {
	a.cursors = append(a.cursors, before)
	return a.nextPage()
}
func (a *joinLeaveActionAPI) nextPage() (*model.PostList, *model.AppError) {
	if a.scanErr != nil {
		return nil, a.scanErr
	}
	page := a.pages[a.scanCalls]
	a.scanCalls++
	return page, nil
}
func (a *joinLeaveActionAPI) DeletePost(id string) *model.AppError {
	if a.deleteErr != nil {
		return a.deleteErr
	}
	a.deleted = append(a.deleted, id)
	if a.onDelete != nil {
		a.onDelete()
	}
	return nil
}
func (a *joinLeaveActionAPI) CreatePost(post *model.Post) (*model.Post, *model.AppError) {
	a.reports = append(a.reports, post)
	return post, nil
}

func joinLeaveTestPlugin(api *joinLeaveActionAPI) *Plugin {
	p := &Plugin{
		configuration: &configuration{
			JoinLeaveFree_OnOffBool: true, JoinLeaveFree_BotUserId: "selector",
			JoinLeaveFree_Cleanup: true, JoinLeaveFree_Admin: true,
			ErrorChannelID: "errors", AuditChannelID: "audit", AuditLevel: "all",
		},
		pluginBot:               model.Bot{UserId: "plugin-bot"},
		joinLeaveFreeSelector:   "selector",
		joinLeaveFreeChannelIDs: map[string]bool{"channel": true},
	}
	p.SetAPI(api)
	return p
}

func joinLeavePage(posts ...*model.Post) *model.PostList {
	list := &model.PostList{Posts: make(map[string]*model.Post)}
	for _, post := range posts {
		list.Order = append(list.Order, post.Id)
		list.Posts[post.Id] = post
	}
	return list
}

func TestJoinLeaveJoinActionsCleanAllPagesAndPromote(t *testing.T) {
	var first []*model.Post
	for i := 0; i < joinLeaveCleanupPageSize; i++ {
		first = append(first, &model.Post{Id: fmt.Sprintf("post-%d", i), ChannelId: "channel"})
	}
	first[0].Type = model.PostTypeJoinChannel
	first[1].Type = model.PostTypeAddToChannel
	last := joinLeavePage(
		&model.Post{Id: "leave", ChannelId: "channel", Type: model.PostTypeLeaveChannel},
		&model.Post{Id: "remove", ChannelId: "channel", Type: model.PostTypeRemoveFromChannel},
		&model.Post{Id: "ordinary", ChannelId: "channel"},
	)
	api := &joinLeaveActionAPI{
		member: &model.ChannelMember{Roles: "channel_user custom_role", SchemeUser: true},
		pages:  []*model.PostList{joinLeavePage(first...), last},
	}
	p := joinLeaveTestPlugin(api)
	p.handleJoinLeaveFreeJoinActions("channel", "selector")

	if api.roleCalls != 1 || !slices.Contains(strings.Fields(api.roles), "custom_role") ||
		!slices.Contains(strings.Fields(api.roles), model.ChannelUserRoleId) ||
		!slices.Contains(strings.Fields(api.roles), model.ChannelAdminRoleId) {
		t.Fatalf("role calls=%d roles=%q", api.roleCalls, api.roles)
	}
	if api.scanCalls != 2 || !slices.Equal(api.cursors, []string{"post-99"}) || !slices.Equal(api.deleted, []string{"post-0", "post-1", "leave", "remove"}) {
		t.Fatalf("scan calls=%d cursors=%v deleted=%v", api.scanCalls, api.cursors, api.deleted)
	}
	if len(api.reports) != 2 || api.reports[0].ChannelId != "audit" || api.reports[1].ChannelId != "audit" {
		t.Fatalf("audit reports=%v", api.reports)
	}
}

func TestJoinLeaveJoinActionsRespectSwitchesAndSelector(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*Plugin)
		userID string
	}{
		{"feature disabled", func(p *Plugin) { p.configuration.JoinLeaveFree_OnOffBool = false }, "selector"},
		{"actions disabled", func(p *Plugin) {
			p.configuration.JoinLeaveFree_Cleanup = false
			p.configuration.JoinLeaveFree_Admin = false
		}, "selector"},
		{"different selector", func(*Plugin) {}, "other"},
		{"selector left", func(p *Plugin) { delete(p.joinLeaveFreeChannelIDs, "channel") }, "selector"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := &joinLeaveActionAPI{}
			p := joinLeaveTestPlugin(api)
			tc.change(p)
			p.handleJoinLeaveFreeJoinActions("channel", tc.userID)
			if api.roleCalls != 0 || api.scanCalls != 0 || len(api.deleted) != 0 || len(api.reports) != 0 {
				t.Fatalf("unexpected actions: %+v", api)
			}
		})
	}
}

func TestJoinLeaveJoinHookStartsActionsForSelector(t *testing.T) {
	api := &joinLeaveActionAPI{
		member:       &model.ChannelMember{Roles: "channel_user"},
		actionCalled: make(chan struct{}),
	}
	p := joinLeaveTestPlugin(api)
	p.configuration.JoinLeaveFree_Cleanup = false
	p.UserHasJoinedChannel(nil, &model.ChannelMember{ChannelId: "channel", UserId: "other"}, nil)
	p.UserHasJoinedChannel(nil, &model.ChannelMember{ChannelId: "channel", UserId: "selector"}, nil)
	select {
	case <-api.actionCalled:
	case <-time.After(5 * time.Second):
		t.Fatal("selector join did not start promotion")
	}
}

func TestJoinLeaveJoinActionsReportFailuresAndRemainIndependent(t *testing.T) {
	api := &joinLeaveActionAPI{
		member:  &model.ChannelMember{Roles: "channel_user"},
		roleErr: model.NewAppError("role", "failed", nil, "sensitive detail", http.StatusForbidden),
		pages:   []*model.PostList{joinLeavePage(&model.Post{Id: "join", ChannelId: "channel", Type: model.PostTypeJoinChannel})},
	}
	p := joinLeaveTestPlugin(api)
	p.handleJoinLeaveFreeJoinActions("channel", "selector")
	if !slices.Equal(api.deleted, []string{"join"}) {
		t.Fatalf("cleanup did not continue after role failure: %v", api.deleted)
	}
	if len(api.reports) != 2 || api.reports[0].ChannelId != "errors" ||
		!strings.Contains(api.reports[0].Message, "channel") ||
		!strings.Contains(api.reports[0].Message, "403") ||
		strings.Contains(api.reports[0].Message, "sensitive detail") {
		t.Fatalf("reports=%v", api.reports)
	}
}

func TestJoinLeaveCleanupStopsWhenDisabled(t *testing.T) {
	api := &joinLeaveActionAPI{
		member: &model.ChannelMember{Roles: "channel_user"},
		pages: []*model.PostList{joinLeavePage(
			&model.Post{Id: "first", ChannelId: "channel", Type: model.PostTypeJoinChannel},
			&model.Post{Id: "second", ChannelId: "channel", Type: model.PostTypeLeaveChannel},
		)},
	}
	p := joinLeaveTestPlugin(api)
	p.configuration.JoinLeaveFree_Admin = false
	api.onDelete = func() {
		p.configurationLock.Lock()
		config := *p.configuration
		config.JoinLeaveFree_Cleanup = false
		p.configuration = &config
		p.configurationLock.Unlock()
	}
	p.handleJoinLeaveFreeJoinActions("channel", "selector")
	if !slices.Equal(api.deleted, []string{"first"}) {
		t.Fatalf("cleanup continued after disable: %v", api.deleted)
	}
}

func TestJoinLeaveCleanupReportsPartialFailure(t *testing.T) {
	api := &joinLeaveActionAPI{
		member:    &model.ChannelMember{Roles: "channel_user"},
		pages:     []*model.PostList{joinLeavePage(&model.Post{Id: "join", ChannelId: "channel", Type: model.PostTypeJoinChannel})},
		deleteErr: model.NewAppError("delete", "failed", nil, "sensitive detail", http.StatusInternalServerError),
	}

	p := joinLeaveTestPlugin(api)
	p.configuration.JoinLeaveFree_Admin = false
	p.handleJoinLeaveFreeJoinActions("channel", "selector")
	if len(api.reports) != 1 || api.reports[0].ChannelId != "errors" ||
		!strings.Contains(api.reports[0].Message, "partial") ||
		!strings.Contains(api.reports[0].Message, "join") ||
		!strings.Contains(api.reports[0].Message, "500") ||
		strings.Contains(api.reports[0].Message, "sensitive detail") {
		t.Fatalf("reports=%v", api.reports)
	}
}

func TestJoinLeaveCleanupScanFailureDoesNotDelete(t *testing.T) {
	api := &joinLeaveActionAPI{
		member:  &model.ChannelMember{Roles: "channel_user"},
		scanErr: model.NewAppError("scan", "failed", nil, "sensitive detail", http.StatusServiceUnavailable),
	}
	p := joinLeaveTestPlugin(api)
	p.configuration.JoinLeaveFree_Admin = false
	p.handleJoinLeaveFreeJoinActions("channel", "selector")
	if len(api.deleted) != 0 || len(api.reports) != 1 || api.reports[0].ChannelId != "errors" ||
		!strings.Contains(api.reports[0].Message, "503") || strings.Contains(api.reports[0].Message, "sensitive detail") {
		t.Fatalf("deleted=%v reports=%v", api.deleted, api.reports)
	}
}

func TestJoinLeaveAlreadyAdminIsNotPromotedAgain(t *testing.T) {
	api := &joinLeaveActionAPI{member: &model.ChannelMember{SchemeAdmin: true}}
	p := joinLeaveTestPlugin(api)
	p.configuration.JoinLeaveFree_Cleanup = false
	p.handleJoinLeaveFreeJoinActions("channel", "selector")
	if api.roleCalls != 0 || len(api.reports) != 0 {
		t.Fatalf("role calls=%d reports=%v", api.roleCalls, api.reports)
	}
}
