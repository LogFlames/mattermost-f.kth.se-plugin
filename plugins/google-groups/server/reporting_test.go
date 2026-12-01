package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
)

type auditTestAPI struct {
	plugin.API
	posts []*model.Post
}

func (a *auditTestAPI) CreatePost(post *model.Post) (*model.Post, *model.AppError) {
	a.posts = append(a.posts, post)
	return post, nil
}

func TestGoogleAuditLevels(t *testing.T) {
	for _, tc := range []struct {
		level string
		want  string
	}{
		{auditLarge, "L"},
		{auditSyncs, "LSS"},
		{auditUsers, "LSSUU"},
		{auditAll, "LSSUUA"},
		{"", "LSSUUA"},
	} {
		t.Run(tc.level, func(t *testing.T) {
			api := &auditTestAPI{}
			p := &Plugin{pluginBot: model.Bot{UserId: "bot"}, configuration: &configuration{
				AuditChannelID: "audit", AuditLevel: tc.level, GoogleGroupChannelTeamAdminThreshold: 30,
			}}
			p.SetAPI(api)
			p.auditConfirmation(googleGroupConfirmation{Action: "channel_add", GroupEmail: "large", MemberCount: 31}, "completed")
			p.auditConfirmation(googleGroupConfirmation{Action: "sync_add", MemberCount: 30}, "completed")
			p.auditConfirmation(googleGroupConfirmation{Action: "sync_remove"}, "completed")
			p.auditConfirmation(googleGroupConfirmation{Action: "channel_add", GroupEmail: "small", MemberCount: 30}, "completed")
			p.auditConfirmation(googleGroupConfirmation{Action: "manage_add"}, "completed")
			p.auditAt(auditAll, "scheduled")
			var got string
			for _, post := range api.posts {
				switch {
				case post.Message == "scheduled":
					got += "A"
				case strings.Contains(post.Message, "sync_add"), strings.Contains(post.Message, "sync_remove"):
					got += "S"
				case strings.Contains(post.Message, "manage_add"):
					got += "U"
				case strings.Contains(post.Message, "group `large`"):
					got += "L"
				case strings.Contains(post.Message, "group `small`"):
					got += "U"
				}
			}
			if got != tc.want {
				t.Fatalf("audit events %q, want %q", got, tc.want)
			}
		})
	}
}

func TestGoogleAuditManualSyncNamesGroups(t *testing.T) {
	api := &auditTestAPI{}
	p := &Plugin{pluginBot: model.Bot{UserId: "bot"}, configuration: &configuration{
		AuditChannelID: "audit", AuditLevel: auditLarge, GoogleGroupChannelTeamAdminThreshold: 30,
	}}
	p.SetAPI(api)
	p.auditConfirmation(googleGroupConfirmation{Action: "sync_now", MemberCount: 31, SyncPreviews: []googleGroupSyncPreview{
		{GroupEmail: "first@example.org"}, {GroupEmail: "second@example.org"},
	}}, "completed")
	if len(api.posts) != 1 || !strings.Contains(api.posts[0].Message, "first@example.org") ||
		!strings.Contains(api.posts[0].Message, "second@example.org") {
		t.Fatalf("manual sync audit missing affected groups: %+v", api.posts)
	}
}

type auditConfigTestAPI struct {
	*defaultChannelTestAPI
	posts []*model.Post
}

func (a *auditConfigTestAPI) CreatePost(post *model.Post) (*model.Post, *model.AppError) {
	a.posts = append(a.posts, post)
	return post, nil
}

func TestGoogleAuditConfiguration(t *testing.T) {
	p, base := newDefaultChannelTestPlugin(t)
	api := &auditConfigTestAPI{defaultChannelTestAPI: base}
	p.SetAPI(api)
	if p.getConfiguration().AuditLevel != auditAll {
		t.Fatal("default audit level must retain scheduled sync audits")
	}
	api.settings["AuditChannelID"] = "audit"
	api.settings["AuditLevel"] = auditSyncs
	api.settings["GoogleGroupsUsergroupSyncs"] = []googleUsergroupSync{{Usergroup: "@first", GroupEmail: "first@fysiksektionen.se"}}
	if err := p.OnConfigurationChange(); err != nil {
		t.Fatal(err)
	}
	api.settings["GoogleGroupsUsergroupSyncs"] = []googleUsergroupSync{{Usergroup: "@first", GroupEmail: "second@fysiksektionen.se"}}
	if err := p.OnConfigurationChange(); err != nil {
		t.Fatal(err)
	}
	if len(api.posts) != 3 || !strings.Contains(api.posts[0].Message, "added") ||
		!strings.Contains(api.posts[1].Message, "removed") || !strings.Contains(api.posts[2].Message, "added") {
		t.Fatalf("usergroup configuration audits: %+v", api.posts)
	}
	api.settings["AuditLevel"] = "invalid"
	if err := p.OnConfigurationChange(); err == nil || p.getConfiguration().AuditLevel != auditSyncs {
		t.Fatalf("invalid audit level was accepted or replaced active settings: %v", err)
	}
}

type auditConsoleTestAPI struct {
	*googleSyncConsoleTestAPI
	posts []*model.Post
}

func (a *auditConsoleTestAPI) CreatePost(post *model.Post) (*model.Post, *model.AppError) {
	a.posts = append(a.posts, post)
	return post, nil
}

func TestGoogleAuditConsoleEvents(t *testing.T) {
	for _, level := range []string{auditLarge, auditSyncs, auditUsers, auditAll} {
		t.Run(level, func(t *testing.T) {
			api := &auditConsoleTestAPI{googleSyncConsoleTestAPI: &googleSyncConsoleTestAPI{
				googleGroupSyncTestAPI: &googleGroupSyncTestAPI{
					categoryTestAPI: &categoryTestAPI{kv: map[string][]byte{}},
					systemAdmins:    map[string]bool{"system": true},
				},
			}}
			p := &Plugin{pluginBot: model.Bot{UserId: "bot"}, configuration: &configuration{
				Enabled: true, ChannelSyncEnabled: true, UsergroupSyncEnabled: true, AuditChannelID: "audit", AuditLevel: level,
			}}
			p.SetAPI(api)
			job := googleGroupSync{TeamID: "team", ChannelID: "channel", GroupEmail: "group@example.org"}
			data, _ := json.Marshal(job)
			api.kv[googleGroupSyncKey(job.TeamID, job.ChannelID, job.GroupEmail)] = data
			body, _ := json.Marshal(map[string]string{"team_id": job.TeamID, "channel_id": job.ChannelID, "group_email": job.GroupEmail, "record_hash": googleGroupRecordHash(data)})
			r := httptest.NewRequest(http.MethodPost, "/google-groups/syncs/stop", bytes.NewReader(body))
			r.Header.Set("Mattermost-User-Id", "system")
			w := httptest.NewRecorder()
			p.ServeHTTP(nil, w, r)
			if w.Code != http.StatusOK {
				t.Fatalf("stop: %d %s", w.Code, w.Body)
			}
			if w = googleSyncConsoleRequest(p, http.MethodGet, "system"); w.Code != http.StatusOK {
				t.Fatalf("overview: %d %s", w.Code, w.Body)
			}
			r = httptest.NewRequest(http.MethodPost, "/google-groups/usergroup-syncs/run", nil)
			r.Header.Set("Mattermost-User-Id", "system")
			w = httptest.NewRecorder()
			p.ServeHTTP(nil, w, r)
			if w.Code != http.StatusOK {
				t.Fatalf("manual run: %d %s", w.Code, w.Body)
			}
			want := 3
			if level == auditLarge {
				want = 0
			} else if level == auditSyncs {
				want = 1
			}
			if len(api.posts) != want {
				t.Fatalf("got %d audit posts, want %d", len(api.posts), want)
			}
		})
	}
}
