package botsettings

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
)

type groupAPI struct {
	group              *model.Group
	pages              [][]*model.User
	err                *model.AppError
	failPage           int
	lookups, pageCalls int
}

func (a *groupAPI) GetGroup(string) (*model.Group, *model.AppError) {
	a.lookups++
	return a.group, nil
}
func (a *groupAPI) GetGroupMemberUsers(_ string, page, size int) ([]*model.User, *model.AppError) {
	a.pageCalls++
	if size != 200 {
		panic("unexpected page size")
	}
	if a.err != nil && page == a.failPage {
		return nil, a.err
	}
	if page >= len(a.pages) {
		return nil, nil
	}
	return a.pages[page], nil
}

func TestResolverPagesUnionsAndRefreshes(t *testing.T) {
	group, first, second, deleted := model.NewId(), model.NewId(), model.NewId(), model.NewId()
	page := make([]*model.User, 200)
	for i := range page {
		page[i] = &model.User{Id: first}
	}
	api := &groupAPI{group: &model.Group{Id: group}, pages: [][]*model.User{page, {
		{Id: second}, {Id: deleted, DeleteAt: 1},
	}}}
	resolver := NewResolver(api)
	permissions := Permissions{Users: []string{first}, Groups: []string{group, group}}
	for i := 0; i < 2; i++ {
		got, err := resolver.Resolve(context.Background(), permissions)
		if err != nil || !reflect.DeepEqual(got, Union([]string{first, second})) {
			t.Fatalf("members %v, error %v", got, err)
		}
	}
	if api.lookups != 1 || api.pageCalls != 2 {
		t.Fatalf("lookups %d, pages %d", api.lookups, api.pageCalls)
	}
	api.pages = [][]*model.User{{{Id: deleted}}}
	got, err := NewResolver(api).Resolve(context.Background(), Permissions{Groups: []string{group}})
	if err != nil || !reflect.DeepEqual(got, []string{deleted}) || api.lookups != 2 {
		t.Fatalf("new request did not refresh membership: %v, %v", got, err)
	}
}

func TestResolverFailsWithoutPartialPermissions(t *testing.T) {
	group, user := model.NewId(), model.NewId()
	for _, tc := range []struct {
		name string
		api  *groupAPI
	}{
		{"missing", &groupAPI{}},
		{"archived", &groupAPI{group: &model.Group{Id: group, DeleteAt: 1}}},
		{"member error", &groupAPI{group: &model.Group{Id: group}, err: &model.AppError{StatusCode: 500}}},
		{"nil member", &groupAPI{group: &model.Group{Id: group}, pages: [][]*model.User{{nil}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NewResolver(tc.api).Resolve(context.Background(), Permissions{Users: []string{user}, Groups: []string{group}})
			var groupErr *GroupError
			if got != nil || !errors.As(err, &groupErr) || groupErr.GroupID != group {
				t.Fatalf("expected contextual failure, got %v, %v", got, err)
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	api := &groupAPI{}
	got, err := NewResolver(api).Resolve(ctx, Permissions{Groups: []string{group}})
	if got != nil || !errors.Is(err, context.Canceled) || api.lookups != 0 {
		t.Fatalf("cancellation ignored: %v, %v", got, err)
	}
}
