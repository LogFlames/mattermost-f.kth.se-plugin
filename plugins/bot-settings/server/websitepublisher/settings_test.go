package websitepublisher

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/botsettings"
	"github.com/mattermost/mattermost/server/public/model"
)

type testAPI struct {
	members []*model.User
	lookups int
	err     *model.AppError
}

func (a *testAPI) GetGroup(id string) (*model.Group, *model.AppError) {
	a.lookups++
	return &model.Group{Id: id}, a.err
}
func (a *testAPI) GetGroupMemberUsers(string, int, int) ([]*model.User, *model.AppError) {
	return a.members, a.err
}

func validSettings() Settings {
	return Settings{
		Channels: []Channel{{ChannelID: model.NewId(), Language: "sv"}},
		Committees: []Committee{{
			Key: "committee", Emoji: "publish-committee", Email: "committee@example.org",
			NameSV: "Committee SV", NameEN: "Committee EN", FeaturedMedia: 42,
		}},
	}
}

func TestResolveIncludesConfiguredFieldsAndPermissionUnions(t *testing.T) {
	s := validSettings()
	global, local, member, group := model.NewId(), model.NewId(), model.NewId(), model.NewId()
	s.GlobalUsers, s.GlobalGroups = []string{global}, []string{group}
	s.Committees[0].Permissions = botsettings.Permissions{Users: []string{local, member}, Groups: []string{group}}
	api := &testAPI{members: []*model.User{{Id: member}}}
	if err := s.Prepare(); err != nil {
		t.Fatal(err)
	}
	response, err := s.Resolve(context.Background(), api)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(response.Channels, s.Channels) || len(response.Committees) != 1 {
		t.Fatalf("missing channel/committee data: %+v", response)
	}
	committee := response.Committees[0]
	if !reflect.DeepEqual(committee.Committee, s.Committees[0]) ||
		!reflect.DeepEqual(committee.AuthenticatedUsers, botsettings.Union([]string{global, local, member})) ||
		!reflect.DeepEqual(response.GlobalPermissions.ResolvedUsers, botsettings.Union([]string{global, member})) || api.lookups != 1 {
		t.Fatalf("lost data or incorrect permissions: %+v, group lookups %d", response, api.lookups)
	}
	encoded, err := json.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	var channels []map[string]string
	if err := json.Unmarshal(decoded["channels"], &channels); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(channels, []map[string]string{{"channel_id": s.Channels[0].ChannelID, "language": "sv"}}) {
		t.Fatalf("channels must contain only ID and language: %s", decoded["channels"])
	}
	var committees []map[string]json.RawMessage
	if err := json.Unmarshal(decoded["committees"], &committees); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"key", "emoji", "email", "name_sv", "name_en", "featured_media", "users", "groups", "authenticated_users"} {
		if _, ok := committees[0][key]; !ok {
			t.Fatalf("missing JSON field %s: %s", key, encoded)
		}
	}
	if _, ok := committees[0]["wp_username"]; ok {
		t.Fatalf("WP usernames must stay bot-side: %s", encoded)
	}
}

func TestEmptySettingsAndResolutionFailure(t *testing.T) {
	s := Settings{}
	if err := s.Prepare(); err != nil {
		t.Fatal(err)
	}
	response, err := s.Resolve(context.Background(), &testAPI{})
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "null") || !strings.Contains(string(encoded), `"channels":[]`) || !strings.Contains(string(encoded), `"committees":[]`) {
		t.Fatalf("empty arrays not preserved: %s", encoded)
	}
	s = validSettings()
	s.Committees[0].Groups = []string{model.NewId()}
	response, err = s.Resolve(context.Background(), &testAPI{err: &model.AppError{StatusCode: 404}})
	if err == nil || response.SchemaVersion != 0 || response.Channels != nil {
		t.Fatalf("returned partial settings after group failure: %+v, %v", response, err)
	}
}

func TestPrepareAcceptsSystemAndCustomEmojiNames(t *testing.T) {
	for _, name := range []string{"eyes", "+1", "publish-committee"} {
		t.Run(name, func(t *testing.T) {
			s := validSettings()
			s.Committees[0].Emoji = name
			if err := s.Prepare(); err != nil {
				t.Fatal(err)
			}
			if s.Committees[0].Emoji != name {
				t.Fatalf("emoji name changed: %q", s.Committees[0].Emoji)
			}
		})
	}
}

func TestPrepareRejectsIncompleteDuplicateAndInvalidRows(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*Settings)
	}{
		{"channel ID", func(s *Settings) { s.Channels[0].ChannelID = "" }},
		{"language", func(s *Settings) { s.Channels[0].Language = "fr" }},
		{"duplicate channel", func(s *Settings) { s.Channels = append(s.Channels, s.Channels[0]) }},
		{"committee key", func(s *Settings) { s.Committees[0].Key = "" }},
		{"emoji", func(s *Settings) { s.Committees[0].Emoji = ":publish:" }},
		{"email", func(s *Settings) { s.Committees[0].Email = "not an email" }},
		{"display email", func(s *Settings) { s.Committees[0].Email = "Committee <committee@example.org>" }},
		{"Swedish name", func(s *Settings) { s.Committees[0].NameSV = "" }},
		{"English name", func(s *Settings) { s.Committees[0].NameEN = "" }},
		{"media ID", func(s *Settings) { s.Committees[0].FeaturedMedia = 0 }},
		{"unsafe media", func(s *Settings) { s.Committees[0].FeaturedMedia = 9007199254740992 }},
		{"duplicate committee", func(s *Settings) { s.Committees = append(s.Committees, s.Committees[0]) }},
		{"duplicate emoji", func(s *Settings) { c := s.Committees[0]; c.Key = "other"; s.Committees = append(s.Committees, c) }},
		{"case-variant emoji", func(s *Settings) {
			c := s.Committees[0]
			c.Key = "other"
			c.Emoji = strings.ToUpper(c.Emoji)
			s.Committees = append(s.Committees, c)
		}},
		{"user ID", func(s *Settings) { s.Committees[0].Users = []string{"invalid"} }},
		{"group ID", func(s *Settings) { s.GlobalGroups = []string{"invalid"} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := validSettings()
			tc.change(&s)
			if err := s.Prepare(); err == nil {
				t.Fatal("accepted invalid settings")
			}
		})
	}
}

func TestPrepareDetachesConfigurationSlices(t *testing.T) {
	s := validSettings()
	user := model.NewId()
	s.Committees[0].Users = []string{user}
	originalChannels, originalCommittees := s.Channels, s.Committees
	originalUsers := s.Committees[0].Users
	if err := s.Prepare(); err != nil {
		t.Fatal(err)
	}
	originalChannels[0].Language = "en"
	originalCommittees[0].Key = "changed"
	originalUsers[0] = model.NewId()
	if s.Channels[0].Language != "sv" || s.Committees[0].Key != "committee" || s.Committees[0].Users[0] != user {
		t.Fatal("configuration snapshot aliases the loader")
	}
}
