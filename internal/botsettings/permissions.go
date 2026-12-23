package botsettings

import (
	"context"
	"fmt"
	"slices"

	"github.com/mattermost/mattermost/server/public/model"
)

type Permissions struct {
	Users  []string `json:"users"`
	Groups []string `json:"groups"`
}

func (p Permissions) Validate() error {
	for _, ids := range [][]string{p.Users, p.Groups} {
		for _, id := range ids {
			if !model.IsValidId(id) {
				return fmt.Errorf("permissions contain an invalid user or group ID")
			}
		}
	}
	return nil
}

// Union returns stable, non-null JSON lists.
func Union(lists ...[]string) []string {
	ids := []string{}
	for _, list := range lists {
		ids = append(ids, list...)
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

type GroupAPI interface {
	GetGroup(string) (*model.Group, *model.AppError)
	GetGroupMemberUsers(string, int, int) ([]*model.User, *model.AppError)
}

type GroupError struct {
	GroupID string
	Err     error
}

func (e *GroupError) Error() string { return fmt.Sprintf("resolve group %s: %v", e.GroupID, e.Err) }
func (e *GroupError) Unwrap() error { return e.Err }

// Resolver must be created per request: its cache only deduplicates that request's lookups.
type Resolver struct {
	api    GroupAPI
	groups map[string][]string
}

func NewResolver(api GroupAPI) *Resolver {
	return &Resolver{api: api, groups: make(map[string][]string)}
}

func (r *Resolver) Resolve(ctx context.Context, permissions Permissions) ([]string, error) {
	if err := permissions.Validate(); err != nil {
		return nil, err
	}
	result := Union(permissions.Users)
	for _, id := range Union(permissions.Groups) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		members, ok := r.groups[id]
		if !ok {
			var err error
			members, err = r.members(ctx, id)
			if err != nil {
				return nil, &GroupError{GroupID: id, Err: err}
			}
			r.groups[id] = members
		}
		result = append(result, members...)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return Union(result), nil
}

func (r *Resolver) members(ctx context.Context, id string) ([]string, error) {
	group, appErr := r.api.GetGroup(id)
	if appErr != nil {
		return nil, appErr
	}
	if group == nil || group.Id != id || group.DeleteAt != 0 {
		return nil, fmt.Errorf("group is missing or archived")
	}
	const pageSize = 200
	members := []string{}
	for page := 0; ; page++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		users, appErr := r.api.GetGroupMemberUsers(id, page, pageSize)
		if appErr != nil {
			return nil, appErr
		}
		for _, user := range users {
			if user == nil || !model.IsValidId(user.Id) {
				return nil, fmt.Errorf("group members include an invalid user")
			}
			if user.DeleteAt == 0 {
				members = append(members, user.Id)
			}
		}
		if len(users) < pageSize {
			return Union(members), nil
		}
	}
}
