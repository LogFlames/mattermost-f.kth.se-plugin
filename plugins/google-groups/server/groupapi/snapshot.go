package groupapi

import (
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

const cloudIdentityURL = "https://cloudidentity.googleapis.com/v1"
const pageSize = 200

// Request reads one Google API response using the caller's delegated identity.
type Request func(endpoint string, result any) error

type Group struct {
	ID                 string `json:"id"`
	ResourceName       string `json:"resourceName,omitempty"`
	Email              string `json:"email"`
	Name               string `json:"name"`
	Description        string `json:"description,omitempty"`
	DirectMembersCount string `json:"directMembersCount"`
}

type Member struct {
	ID                 string `json:"id"`
	Name               string `json:"name,omitempty"`
	Email              string `json:"email"`
	Role               string `json:"role"`
	Type               string `json:"type"`
	Status             string `json:"status"`
	PreferredMemberKey struct {
		ID string `json:"id"`
	} `json:"preferredMemberKey,omitempty"`
}

type Snapshot struct {
	Group   Group
	Members []Member
}

func DirectorySnapshot(read Request, baseURL, groupEmail string, includeDerived bool) (*Snapshot, error) {
	var group Group
	groupURL := baseURL + "/groups/" + url.PathEscape(groupEmail)
	if err := read(groupURL, &group); err != nil {
		return nil, fmt.Errorf("get group details: %w", err)
	}
	group.Email = strings.ToLower(group.Email)
	if group.Email == "" {
		return nil, fmt.Errorf("Google Group response did not contain an e-mail address")
	}
	groupKey := group.ID
	if groupKey == "" {
		groupKey = group.Email
	}
	members := make([]Member, 0)
	pageToken := ""
	for {
		query := url.Values{"maxResults": {strconv.Itoa(pageSize)}}
		if includeDerived {
			query.Set("includeDerivedMembership", "true")
		}
		if pageToken != "" {
			query.Set("pageToken", pageToken)
		}
		var page struct {
			Members       []Member `json:"members"`
			NextPageToken string   `json:"nextPageToken"`
		}
		endpoint := baseURL + "/groups/" + url.PathEscape(groupKey) + "/members?" + query.Encode()
		if err := read(endpoint, &page); err != nil {
			return nil, fmt.Errorf("list group members: %w", err)
		}
		members = append(members, page.Members...)
		if page.NextPageToken == "" {
			break
		}
		pageToken = page.NextPageToken
	}
	SortMembers(members)
	return &Snapshot{Group: group, Members: members}, nil
}

func CloudIdentitySnapshot(read Request, groupEmail string) (*Snapshot, error) {
	query := url.Values{"groupKey.id": {groupEmail}}
	var lookup struct {
		Name string `json:"name"`
	}
	if err := read(cloudIdentityURL+"/groups:lookup?"+query.Encode(), &lookup); err != nil {
		return nil, fmt.Errorf("look up group with Cloud Identity: %w", err)
	}
	groupID, ok := strings.CutPrefix(lookup.Name, "groups/")
	if !ok || groupID == "" || strings.ContainsAny(groupID, "/\\?#") {
		return nil, fmt.Errorf("Cloud Identity returned an invalid Google Group resource name")
	}

	var identityGroup struct {
		Name     string `json:"name"`
		Display  string `json:"displayName"`
		Desc     string `json:"description"`
		GroupKey struct {
			ID string `json:"id"`
		} `json:"groupKey"`
	}
	groupEndpoint := cloudIdentityURL + "/groups/" + url.PathEscape(groupID)
	if err := read(groupEndpoint, &identityGroup); err != nil {
		return nil, fmt.Errorf("get group details with Cloud Identity: %w", err)
	}
	if identityGroup.Name != lookup.Name || strings.TrimSpace(identityGroup.GroupKey.ID) == "" {
		return nil, fmt.Errorf("Cloud Identity returned incomplete Google Group details")
	}
	group := Group{
		ResourceName: identityGroup.Name,
		Email:        strings.ToLower(identityGroup.GroupKey.ID),
		Name:         identityGroup.Display,
		Description:  identityGroup.Desc,
	}

	members := make([]Member, 0)
	pageToken := ""
	for {
		query := url.Values{
			"pageSize": {strconv.Itoa(pageSize)},
			"view":     {"FULL"},
		}
		if pageToken != "" {
			query.Set("pageToken", pageToken)
		}
		var page struct {
			Memberships   []Member `json:"memberships"`
			NextPageToken string   `json:"nextPageToken"`
		}
		endpoint := cloudIdentityURL + "/" + identityGroup.Name + "/memberships?" + query.Encode()
		if err := read(endpoint, &page); err != nil {
			return nil, fmt.Errorf("list group members with Cloud Identity: %w", err)
		}
		for _, member := range page.Memberships {
			if member.Email == "" {
				member.Email = member.PreferredMemberKey.ID
			}
			members = append(members, member)
		}
		if page.NextPageToken == "" {
			break
		}
		pageToken = page.NextPageToken
	}
	SortMembers(members)
	return &Snapshot{Group: group, Members: members}, nil
}

func SortMembers(members []Member) {
	sort.Slice(members, func(i, j int) bool {
		left, right := strings.ToLower(members[i].Email), strings.ToLower(members[j].Email)
		if left == right {
			return members[i].Email < members[j].Email
		}
		return left < right
	})
}
