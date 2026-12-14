package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/reporting"
	"github.com/mattermost/mattermost/server/public/model"
)

const digestPreviewPrefix = "admin_digest_preview_"

var (
	errDigestCoverageBusy    = errors.New("digest coverage has pending work")
	errDigestCoveragePartial = errors.New("digest coverage reset may be partial")
)

type adminDigestPreview struct {
	UserID    string    `json:"user_id"`
	Cadence   string    `json:"cadence"`
	SiteURL   string    `json:"site_url"`
	ExpiresAt int64     `json:"expires_at"`
	Run       digestRun `json:"run"`
}

func (p *Plugin) serveAdmin(w http.ResponseWriter, r *http.Request) {
	fail := func(status int, message string) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"message": message})
	}
	userID := r.Header.Get("Mattermost-User-Id")
	if userID == "" {
		fail(http.StatusUnauthorized, "Sign in to use the admin dashboard.")
		return
	}
	if !p.API.HasPermissionTo(userID, model.PermissionManageSystem) {
		fail(http.StatusForbidden, "Only system admins can access the admin dashboard.")
		return
	}
	config, botID := p.snapshot()
	if !config.Enabled {
		fail(http.StatusServiceUnavailable, "The digest feature is disabled.")
		return
	}
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/admin/capabilities":
		_ = json.NewEncoder(w).Encode(map[string]any{"version": 1, "actions": []string{"digest_test", "digest_clear_coverage"}})
		return
	case r.Method == http.MethodGet && r.URL.Path == "/admin/options":
		_ = json.NewEncoder(w).Encode(map[string]any{"system_admin": true, "teams": []any{}, "channels": []any{}})
		return
	case r.Method == http.MethodPost && r.URL.Path == "/admin/digest-preview":
		var input struct {
			Cadence  string `json:"cadence"`
			Language string `json:"language"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&input) != nil || (input.Cadence != "daily" && input.Cadence != "weekly") ||
			(input.Language != "sv" && input.Language != "en") {
			fail(http.StatusBadRequest, "Choose a valid digest and language.")
			return
		}
		if err := p.validateConfiguration(config); err != nil {
			p.report("Could not prepare test digest", err)
			fail(http.StatusServiceUnavailable, "The digest configuration is invalid.")
			return
		}
		destinations, err := digestDestinations(config, input.Cadence)
		if err != nil {
			fail(http.StatusBadRequest, "Choose a valid digest.")
			return
		}
		index := slices.IndexFunc(destinations, func(d digestDestination) bool { return d.Language == input.Language })
		if index < 0 {
			fail(http.StatusBadRequest, "The selected digest destination is not configured.")
			return
		}
		channel, appErr := p.API.GetChannel(destinations[index].ChannelID)
		if appErr != nil || channel == nil {
			p.report("Could not load test digest destination", fmt.Errorf("channel %s: %v", destinations[index].ChannelID, appErr), "channel_id", destinations[index].ChannelID)
			fail(http.StatusServiceUnavailable, "Could not load the selected digest destination.")
			return
		}
		channelName := strings.TrimSpace(channel.DisplayName)
		if channelName == "" {
			channelName = channel.Name
		}
		if channelName == "" {
			channelName = channel.Id
		}
		siteURL, err := p.siteURL()
		if err != nil {
			p.report("Could not prepare test digest", err)
			fail(http.StatusServiceUnavailable, "Mattermost SiteURL is not configured.")
			return
		}
		location, err := time.LoadLocation("Europe/Stockholm")
		if err != nil {
			p.report("Could not prepare test digest", err)
			fail(http.StatusInternalServerError, "Could not load the digest timezone.")
			return
		}
		now := time.Now().In(location)
		timing, err := parseDigestTiming(config)
		if err != nil {
			p.report("Could not prepare test digest", err)
			fail(http.StatusInternalServerError, "The digest timing configuration is invalid.")
			return
		}
		since, _ := digestWindow(timing, input.Cadence, time.Time{}, now)
		run, excluded, err := p.prepareDigest(config, botID, siteURL, input.Cadence, since, now, now, []digestDestination{destinations[index]}, destinations, "**TEST DIGEST / TESTUTSKICK**\n\n", nil)
		if err != nil {
			p.report("Could not generate test digest", err, "cadence", input.Cadence, "language", input.Language)
			fail(http.StatusInternalServerError, "Could not generate the test digest. Check the server logs.")
			return
		}
		preview := adminDigestPreview{UserID: userID, Cadence: input.Cadence, SiteURL: siteURL, ExpiresAt: time.Now().Add(5 * time.Minute).UnixMilli(), Run: *run}
		if err := p.validateAdminDigest(userID, preview); err != nil {
			fail(http.StatusConflict, "The digest configuration or source posts changed. Generate a new preview.")
			return
		}
		id := model.NewId()
		data, err := json.Marshal(preview)
		if err != nil {
			fail(http.StatusInternalServerError, "Could not save the test digest.")
			return
		}
		if appErr := p.API.KVSetWithExpiry(digestPreviewPrefix+id, data, 300); appErr != nil {
			p.report("Could not save test digest", appErr)
			fail(http.StatusInternalServerError, "Could not save the test digest.")
			return
		}
		parts := make([]string, 0, len(run.Parts))
		for _, part := range run.Parts {
			parts = append(parts, part.Message)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": id, "expires_at": preview.ExpiresAt, "parts": parts, "excluded": excluded, "channel_id": destinations[index].ChannelID, "channel_name": channelName})
		return
	case r.Method == http.MethodPost && r.URL.Path == "/admin/digest-publish":
		p.publishAdminDigest(w, r, userID, fail)
		return
	case r.Method == http.MethodPost && r.URL.Path == "/admin/digest-clear-state":
		var input struct {
			Confirm bool `json:"confirm"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&input) != nil || !input.Confirm {
			fail(http.StatusBadRequest, "Confirm clearing daily and weekly digest coverage.")
			return
		}
		p.mu.RLock()
		digestLock := p.digestLock
		p.mu.RUnlock()
		if digestLock == nil {
			fail(http.StatusServiceUnavailable, "Digest worker lock is unavailable.")
			return
		}
		if err := digestLock.LockWithContext(r.Context()); err != nil {
			p.report("Could not lock digest coverage for reset", err)
			fail(http.StatusServiceUnavailable, "Could not safely clear digest coverage. Try again.")
			return
		}
		defer digestLock.Unlock()
		if err := p.clearDigestCoverage(time.Now()); err != nil {
			switch {
			case errors.Is(err, errDigestCoverageBusy):
				fail(http.StatusConflict, "A digest has pending work. Resolve it before clearing coverage.")
			case errors.Is(err, errDigestCoveragePartial):
				p.report("Could not clear digest coverage", err)
				fail(http.StatusInternalServerError, "Coverage reset may be partial. Check server logs and digest state before retrying.")
			default:
				p.report("Could not clear digest coverage", err)
				fail(http.StatusInternalServerError, "Could not clear digest coverage. Check the server logs.")
			}
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{
			"message": "Daily and weekly coverage reset for all teams. The next digests will reconsider posts from the previous 24 hours (daily) and 7 days (weekly).",
		})
		return
	default:
		fail(http.StatusNotFound, "Not found.")
	}
}

func (p *Plugin) clearDigestCoverage(now time.Time) error {
	config, _ := p.snapshot()
	timing, err := parseDigestTiming(config)
	if err != nil {
		return err
	}
	for _, cadence := range []string{"daily", "weekly"} {
		state, err := p.readState(cadence)
		if err != nil {
			return err
		}
		if state.Pending != nil {
			return fmt.Errorf("%w: %s", errDigestCoverageBusy, cadence)
		}
	}
	for _, cadence := range []string{"daily", "weekly"} {
		window, _ := timing.window(cadence)
		state := digestState{Through: now.Add(-window).UnixMilli()}
		if err := p.writeState(cadence, state); err != nil {
			if cadence == "weekly" {
				return fmt.Errorf("%w: daily state was reset but weekly state could not be saved: %v", errDigestCoveragePartial, err)
			}
			return fmt.Errorf("save daily digest state: %w", err)
		}
	}
	return nil
}

func (p *Plugin) validateAdminDigest(userID string, preview adminDigestPreview) error {
	if !p.API.HasPermissionTo(userID, model.PermissionManageSystem) || preview.UserID != userID || time.Now().UnixMilli() >= preview.ExpiresAt {
		return fmt.Errorf("test digest authorization expired")
	}
	config, _ := p.snapshot()
	if !config.Enabled {
		return fmt.Errorf("digest disabled")
	}
	hash, err := digestContentConfigHash(config)
	if err != nil || hash != preview.Run.ConfigHash {
		return fmt.Errorf("digest configuration changed")
	}
	if err := p.validateConfiguration(config); err != nil {
		return err
	}
	siteURL, err := p.siteURL()
	if err != nil || siteURL != preview.SiteURL {
		return fmt.Errorf("Mattermost SiteURL changed")
	}
	destinations, err := digestDestinations(config, preview.Cadence)
	if err != nil || len(preview.Run.Destinations) != 1 || !slices.Contains(destinations, preview.Run.Destinations[0]) {
		return fmt.Errorf("digest destination changed")
	}
	svBot, enBot := p.publicationBots()
	for _, part := range preview.Run.Parts {
		destination := preview.Run.Destinations[0]
		if part.ChannelID != destination.ChannelID || (destination.Language == "sv" && (svBot == "" || part.UserID != svBot)) ||
			(destination.Language == "en" && (enBot == "" || part.UserID != enBot)) {
			return fmt.Errorf("digest publisher changed")
		}
	}
	for _, ref := range preview.Run.References {
		post, appErr := p.API.GetPost(ref.ID)
		if appErr != nil || post == nil || post.DeleteAt != 0 || post.UpdateAt != ref.UpdateAt || post.ChannelId != ref.ChannelID {
			return fmt.Errorf("digest source %s changed or is unavailable", ref.ID)
		}
	}
	return nil
}

func (p *Plugin) publishAdminDigest(w http.ResponseWriter, r *http.Request, userID string, fail func(int, string)) {
	var input struct {
		PreviewID string `json:"preview_id"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&input) != nil || !model.IsValidId(input.PreviewID) {
		fail(http.StatusBadRequest, "Generate a test digest preview first.")
		return
	}
	key := digestPreviewPrefix + input.PreviewID
	data, appErr := p.API.KVGet(key)
	if appErr != nil {
		p.report("Could not load test digest", appErr)
		fail(http.StatusInternalServerError, "Could not load the test digest.")
		return
	}
	var preview adminDigestPreview
	if json.Unmarshal(data, &preview) != nil || p.validateAdminDigest(userID, preview) != nil {
		fail(http.StatusConflict, "The preview expired, belongs to another user, or its source changed. Generate a new preview.")
		return
	}
	if len(preview.Run.Parts) == 0 {
		fail(http.StatusBadRequest, "The test digest is empty and cannot be published.")
		return
	}
	consumed, appErr := p.API.KVSetWithOptions(key, nil, model.PluginKVSetOptions{Atomic: true, OldValue: data})
	if appErr != nil {
		p.report("Could not consume test digest", appErr)
		fail(http.StatusInternalServerError, "Could not start publishing the test digest.")
		return
	}
	if !consumed {
		fail(http.StatusConflict, "This preview was already used. Generate a new preview.")
		return
	}
	for _, part := range preview.Run.Parts {
		if err := p.validateAdminDigest(userID, preview); err != nil {
			p.report("Test digest publication interrupted", err, "channel_id", part.ChannelID, "post_id", part.ID)
			fail(http.StatusConflict, "Test publication was interrupted; some parts may have been posted. Check the destination before retrying.")
			return
		}
		post := &model.Post{UserId: part.UserID, ChannelId: part.ChannelID, Message: part.Message}
		post.AddProp(digestPartProperty, part.ID)
		created, err := p.API.CreatePost(post)
		if err != nil || created == nil || !model.IsValidId(created.Id) {
			p.report("Test digest publication outcome unknown", fmt.Errorf("digest part %s: %v", part.ID, err), "channel_id", part.ChannelID)
			fail(http.StatusBadGateway, "Test publication may have partially or fully succeeded. Check the destination before retrying.")
			return
		}
	}
	config, botID := p.snapshot()
	if reporting.AuditLevelEnabled(config.AuditLevel) {
		if err := reporting.Audit(p.API, botID, config.AuditChannelID, fmt.Sprintf("Test digest published by `%s` to channel `%s` (%s, %s).", userID, preview.Run.Destinations[0].ChannelID, preview.Cadence, preview.Run.Destinations[0].Language)); err != nil {
			p.report("Could not record test digest audit", err)
		}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"message": "Test digest published. Scheduled coverage was not changed."})
}
