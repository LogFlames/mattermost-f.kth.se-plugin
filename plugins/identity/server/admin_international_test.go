package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/dashboard"
	"github.com/mattermost/mattermost/server/public/model"
)

func TestInternationalDashboardPreviewPaginatesAndQueuesOnlyReviewedScope(t *testing.T) {
	p, base := newAdminTestPlugin(t)
	teamID, channelID := model.NewId(), model.NewId()
	api := &dashboardIdentityAPI{
		adminTestAPI: base, kv: map[string][]byte{}, teamID: teamID,
		channel: &model.Channel{Id: channelID, TeamId: teamID, Type: model.ChannelTypeOpen},
	}
	api.users = nil
	for i := 0; i < 102; i++ {
		api.users = append(api.users, &model.User{Id: model.NewId(), Username: fmt.Sprintf("member-%03d", i)})
	}
	api.settings = map[string]any{
		"internationalstudents_defaultchannels": []string{channelID, channelID},
		"internationalstudents_users":           []string{api.users[0].Id, api.users[100].Id},
	}
	p.SetAPI(api)
	p.setConfiguration(&configuration{Enabled: true, InternationalStudents_OnOffBool: true})
	input := dashboard.Input{Action: "internationals", TeamID: teamID}
	preview, err := p.buildAdminPreview(context.Background(), "admin", input)
	if err != nil || len(preview.Changes) != 2 {
		t.Fatalf("unexpected paginated preview: %+v err=%v", preview, err)
	}
	result := p.applyAdminPreview(context.Background(), "admin", input, "", preview)
	if result["queued"] != 2 || result["failed"] != 0 || len(api.kv) != 2 {
		t.Fatalf("unexpected queue result: %+v", result)
	}
	for _, data := range api.kv {
		var job onboardingRetry
		if err := json.Unmarshal(data, &job); err != nil || job.Full || job.TeamID != teamID || len(job.ChannelIDs) != 1 || job.ChannelIDs[0] != channelID {
			t.Fatalf("queued work exceeded preview: %s", data)
		}
	}
	api.channel.TeamId = model.NewId()
	if _, err := p.buildAdminPreview(context.Background(), "admin", input); err == nil || err.StatusCode != http.StatusForbidden {
		t.Fatal("cross-team channel without permission was accepted")
	}
}
