package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/mistral"
	"github.com/LogFlames/mattermost-f.kth.se-plugin/internal/reporting"
	"github.com/mattermost/mattermost/server/public/model"
)

var errDigestSourceDeleted = errors.New("digest source was deleted")

type digestPostRef struct {
	ID        string `json:"id"`
	ChannelID string `json:"channel_id"`
	UpdateAt  int64  `json:"update_at"`
}

type digestPart struct {
	ID        string `json:"id"`
	PostID    string `json:"post_id,omitempty"`
	UserID    string `json:"user_id"`
	ChannelID string `json:"channel_id"`
	Message   string `json:"message"`
	Attempted bool   `json:"attempted,omitempty"`
	Posted    bool   `json:"posted"`
	Skipped   bool   `json:"skipped,omitempty"`
}

type digestRun struct {
	Slot         int64               `json:"slot"`
	Through      int64               `json:"through"`
	ConfigHash   string              `json:"config_hash"`
	Destinations []digestDestination `json:"destinations"`
	References   []digestPostRef     `json:"references"`
	Parts        []digestPart        `json:"parts"`
}

type digestExcludedCandidate struct {
	ID       string          `json:"id"`
	Kind     string          `json:"kind"`
	Verdict  string          `json:"verdict"`
	Title    string          `json:"title,omitempty"`
	Text     string          `json:"text,omitempty"`
	Context  string          `json:"context,omitempty"`
	Messages []digestMessage `json:"messages,omitempty"`
}

type digestState struct {
	Slot           int64      `json:"slot"`
	Through        int64      `json:"through"`
	GenerationSlot int64      `json:"generation_slot,omitempty"`
	Pending        *digestRun `json:"pending,omitempty"`
}

type digestDestination struct {
	Language  string `json:"language"`
	ChannelID string `json:"channel_id"`
}

func digestDestinations(config configuration, cadence string) ([]digestDestination, error) {
	var swedish, english string
	switch cadence {
	case "daily":
		swedish, english = config.DailySV, config.DailyEN
	case "weekly":
		swedish, english = config.WeeklySV, config.WeeklyEN
	default:
		return nil, fmt.Errorf("invalid digest cadence %q", cadence)
	}
	var destinations []digestDestination
	if swedish != "" {
		destinations = append(destinations, digestDestination{Language: "sv", ChannelID: swedish})
	}
	if english != "" {
		destinations = append(destinations, digestDestination{Language: "en", ChannelID: english})
	}
	return destinations, nil
}

func digestContentConfigHash(config configuration) (string, error) {
	config.DailySV, config.DailyEN, config.WeeklySV, config.WeeklyEN = "", "", "", ""
	config.DailyTime, config.WeeklyDay, config.WeeklyTime = "", "", ""
	config.LeadTimeMinutes, config.SlotGraceMinutes = "", ""
	config.DailyInitialHours, config.DailyMaxAgeHours, config.WeeklyInitialDays, config.WeeklyMaxAgeDays = "", "", "", ""
	raw, err := json.Marshal(config)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

func (p *Plugin) readState(cadence string) (digestState, error) {
	var state digestState
	data, appErr := p.API.KVGet("digest_state_" + cadence)
	if appErr != nil {
		return state, fmt.Errorf("read %s digest state: %w", cadence, appErr)
	}
	if len(data) != 0 {
		if err := json.Unmarshal(data, &state); err != nil {
			return state, fmt.Errorf("decode %s digest state: %w", cadence, err)
		}
	}
	return state, nil
}

func (p *Plugin) writeState(cadence string, state digestState) error {
	data, err := json.Marshal(state)
	if err != nil {
		return fmt.Errorf("encode %s digest state: %w", cadence, err)
	}
	if appErr := p.API.KVSet("digest_state_"+cadence, data); appErr != nil {
		return fmt.Errorf("save %s digest state: %w", cadence, appErr)
	}
	return nil
}

func (p *Plugin) runDue(ctx context.Context) {
	config, botID := p.snapshot()
	swedishBotID, englishBotID := p.publicationBots()
	if !config.Enabled || botID == "" || swedishBotID == "" || englishBotID == "" || ctx.Err() != nil {
		return
	}
	if config.DailySV == "" && config.DailyEN == "" && config.WeeklySV == "" && config.WeeklyEN == "" {
		return
	}
	location, err := time.LoadLocation("Europe/Stockholm")
	if err != nil {
		p.report("Could not load digest timezone", err)
		return
	}
	if err := p.validateConfiguration(config); err != nil {
		p.report("Invalid digest configuration", err)
		return
	}
	siteURL, err := p.siteURL()
	if err != nil {
		p.report("Could not prepare digest", err)
		return
	}
	now := time.Now().In(location)
	feedbackCadence := "daily"
	if config.DailySV == "" && config.DailyEN == "" {
		feedbackCadence = "weekly"
	}
	_, currentErr := p.collectCurrent(config, botID, siteURL, feedbackCadence, now)
	if currentErr != nil {
		p.report("Could not read current-information items", currentErr, "channel_id", config.CurrentChannel)
		return
	}
	for _, cadence := range []string{"daily", "weekly"} {
		if ctx.Err() != nil {
			return
		}
		latestConfig, _ := p.snapshot()
		if !latestConfig.Enabled {
			return
		}
		if err := p.processCadence(latestConfig, botID, siteURL, cadence, now); err != nil {
			p.report("Could not publish "+cadence+" digest", err)
		}
	}
}

func digestRunStarted(run *digestRun) bool {
	return slices.ContainsFunc(run.Parts, func(part digestPart) bool { return part.Attempted || part.Posted || part.Skipped })
}

func (p *Plugin) processCadence(config configuration, botID, siteURL, cadence string, now time.Time) error {
	destinations, err := digestDestinations(config, cadence)
	if err != nil {
		return err
	}
	if len(destinations) == 0 {
		return nil
	}
	state, err := p.readState(cadence)
	if err != nil {
		return err
	}
	timing, err := parseDigestTiming(config)
	if err != nil {
		return err
	}
	slot, err := latestDigestSlot(cadence, config.DailyTime, config.WeeklyDay, config.WeeklyTime, now, now.Location())
	if err != nil {
		return err
	}
	generationSlot, err := latestDigestSlot(cadence, config.DailyTime, config.WeeklyDay, config.WeeklyTime, now.Add(timing.Lead), now.Location())
	if err != nil {
		return err
	}
	if state.Pending == nil && state.Slot == 0 {
		// First time this cadence is enabled (or its coverage was reset): wait for the next scheduled slot.
		state.Slot = slot.UnixMilli()
		if state.Through == 0 {
			state.Through = now.UnixMilli()
		}
		if err := p.writeState(cadence, state); err != nil {
			return err
		}
		if generationSlot.UnixMilli() <= slot.UnixMilli() {
			return nil
		}
	}
	if state.Pending == nil && generationSlot.UnixMilli() <= state.Slot {
		return nil
	}
	if state.Pending == nil && generationSlot.UnixMilli() <= state.GenerationSlot {
		return nil
	}
	grace := timing.Grace
	if state.Pending == nil && now.Sub(generationSlot) > grace {
		// The slot was missed (downtime or re-enablement); skip it without publishing and keep coverage for the next one.
		state.Slot = generationSlot.UnixMilli()
		if err := p.writeState(cadence, state); err != nil {
			return err
		}
		p.report("Skipped a missed "+cadence+" digest slot", fmt.Errorf("slot %s is older than the permitted delay", generationSlot.Format(time.RFC3339)))
		return nil
	}
	if state.Pending != nil && now.Sub(time.UnixMilli(state.Pending.Slot)) > grace && !digestRunStarted(state.Pending) {
		slotAt := time.UnixMilli(state.Pending.Slot)
		state.Slot, state.Pending = state.Pending.Slot, nil
		if err := p.writeState(cadence, state); err != nil {
			return err
		}
		p.report("Discarded a stale pending "+cadence+" digest", fmt.Errorf("slot %s is older than the permitted delay", slotAt.Format(time.RFC3339)))
		return nil
	}
	if state.Pending == nil {
		last := time.Time{}
		if state.Through != 0 {
			last = time.UnixMilli(state.Through)
		}
		since, missed := digestWindow(timing, cadence, last, now)
		if missed {
			p.report("Digest catch-up exceeded the permitted age", fmt.Errorf("%s digest has older uncovered posts", cadence))
		}
		reserveGeneration := func() error {
			if state.GenerationSlot == generationSlot.UnixMilli() {
				return nil
			}
			state.GenerationSlot = generationSlot.UnixMilli()
			return p.writeState(cadence, state)
		}
		run, _, err := p.prepareDigest(config, botID, siteURL, cadence, since, now, generationSlot, destinations, destinations, "", reserveGeneration)
		if err != nil {
			if errors.Is(err, errDigestSourceDeleted) {
				return nil
			}
			return err
		}
		state.Pending = run
		state.GenerationSlot = 0
		if err := p.writeState(cadence, state); err != nil {
			return err
		}
	}
	if now.Before(time.UnixMilli(state.Pending.Slot)) {
		return nil
	}
	publishedSlot := time.UnixMilli(state.Pending.Slot)
	if err := p.publishRun(cadence, &state); err != nil {
		if state.Pending == nil && errors.Is(err, errDigestSourceDeleted) {
			return nil
		}
		return err
	}
	published := slices.ContainsFunc(state.Pending.Parts, func(part digestPart) bool { return part.Posted })
	state.Slot, state.Through = state.Pending.Slot, state.Pending.Through
	state.Pending = nil
	if err := p.writeState(cadence, state); err != nil {
		return err
	}
	if reporting.AuditLevelEnabled(config.AuditLevel) {
		message := fmt.Sprintf("Published %s digest for slot `%s`.", cadence, publishedSlot.Format(time.RFC3339))
		if !published {
			message = fmt.Sprintf("No %s digest published for slot `%s`: there was nothing to include.", cadence, publishedSlot.Format(time.RFC3339))
		}
		if err := reporting.Audit(p.API, botID, config.AuditChannelID, message); err != nil {
			p.report("Could not record digest audit", err)
		}
	}
	return nil
}

func (p *Plugin) prepareDigest(config configuration, botID, siteURL, cadence string, since, now, slot time.Time, destinations, expected []digestDestination, prefix string, beforeRequest func() error) (*digestRun, []digestExcludedCandidate, error) {
	current, err := p.collectCurrent(config, botID, siteURL, cadence, now)
	if err != nil {
		return nil, nil, err
	}
	for _, candidate := range current {
		if candidate.RootID != "" && candidate.ChannelID == config.CurrentChannel {
			p.report("Digest link may not be reachable by all members", fmt.Errorf("the linked post is in a private channel"),
				"item_id", strings.TrimPrefix(candidate.ID, "current:"), "linked_post_id", candidate.RootID, "channel_id", config.CurrentChannel)
		}
	}
	candidatesByLanguage := make(map[string][]digestCandidate, len(destinations))
	var languages []string
	allCandidates := make([]digestCandidate, 0)
	seenCandidates := make(map[string]bool)
	for _, destination := range destinations {
		if _, exists := candidatesByLanguage[destination.Language]; exists {
			continue
		}
		languages = append(languages, destination.Language)
		recent, collectErr := p.collectRecent(config, botID, cadence, destination.Language, since, now)
		if collectErr != nil {
			return nil, nil, collectErr
		}
		candidates := append(recent, current...)
		candidatesByLanguage[destination.Language] = candidates
		for _, candidate := range candidates {
			if !seenCandidates[candidate.ID] {
				allCandidates = append(allCandidates, candidate)
				seenCandidates[candidate.ID] = true
			}
		}
	}
	references, err := p.captureReferences(allCandidates, siteURL, now.Location())
	if err != nil {
		return nil, nil, err
	}
	maxPromptBytes, err := parseBoundedInt(config.MaxPromptBytes, defaultMaxPromptBytes, 1000, 1000000)
	if err != nil {
		return nil, nil, err
	}
	client := mistral.NewClient(config.APIKey, config.Model.ID)
	client.MaxRetries = 0
	if config.Model.ReasoningEffort != "" {
		client.ReasoningEffort = config.Model.ReasoningEffort
	}
	resultsByLanguage := make(map[string][]digestResult, len(candidatesByLanguage))
	for _, language := range languages {
		candidates := candidatesByLanguage[language]
		systemPrompt := buildDigestSystemPrompt(config.SystemPrompt, config.Dictionary)
		languageName := "English"
		if language == "sv" {
			languageName = "Swedish"
		}
		userPrompt := config.UserPrompt + fmt.Sprintf(
			" Output language: %s (%s). Write titles and text in it. Summarize source content already in this language without translating it; translate only details needed from other-language messages.",
			languageName, language,
		)
		results, generateErr := generateDigest(enabledDigestClient{plugin: p, client: client, cadence: cadence, destinations: expected, beforeRequest: beforeRequest}, systemPrompt, userPrompt, candidates, cadence, []string{language}, now, maxPromptBytes)
		if generateErr != nil {
			return nil, nil, generateErr
		}
		resultsByLanguage[language] = results
	}
	hash, err := digestContentConfigHash(config)
	if err != nil {
		return nil, nil, err
	}
	run := &digestRun{Slot: slot.UnixMilli(), Through: now.UnixMilli(), ConfigHash: hash, Destinations: destinations, References: references}
	excluded := make([]digestExcludedCandidate, 0)
	if len(destinations) == 1 {
		destination := destinations[0]
		resultsByID := make(map[string]digestResult, len(resultsByLanguage[destination.Language]))
		for _, result := range resultsByLanguage[destination.Language] {
			resultsByID[result.ID] = result
		}
		for _, candidate := range candidatesByLanguage[destination.Language] {
			result := resultsByID[candidate.ID]
			if result.Verdict == "outdated" || result.Verdict == "irrelevant" {
				excluded = append(excluded, digestExcludedCandidate{
					ID: candidate.ID, Kind: candidate.Kind, Verdict: result.Verdict,
					Title: candidate.Title, Text: candidate.Text, Context: candidate.Context, Messages: candidate.Messages,
				})
			}
		}
	}
	swedishBotID, englishBotID := p.publicationBots()
	publishers := map[string]string{"sv": swedishBotID, "en": englishBotID}
	for _, destination := range destinations {
		language := destination.Language
		if publishers[language] == "" {
			return nil, nil, fmt.Errorf("digest publisher for %s is unavailable", language)
		}
		text, renderErr := renderDigest(siteURL, cadence, language, now, candidatesByLanguage[language], resultsByLanguage[language])
		if renderErr != nil {
			return nil, nil, renderErr
		}
		var parts []string
		if text == "" && ((cadence == "daily" && config.DailySendEmpty) || (cadence == "weekly" && config.WeeklySendEmpty)) {
			parts = []string{renderEmptyDigest(cadence, language, slot)}
		} else {
			var splitErr error
			parts, splitErr = splitDigest(text, model.PostMessageMaxRunesV1-utf8.RuneCountInString(prefix))
			if splitErr != nil {
				return nil, nil, splitErr
			}
		}
		for _, part := range parts {
			run.Parts = append(run.Parts, digestPart{ID: model.NewId(), UserID: publishers[language], ChannelID: destination.ChannelID, Message: prefix + part})
		}
	}
	if err := p.checkDigestDestinations(cadence, expected); err != nil {
		return nil, nil, err
	}
	return run, excluded, nil
}

func (p *Plugin) captureReferences(candidates []digestCandidate, siteURL string, location *time.Location) ([]digestPostRef, error) {
	refs := map[string]digestPostRef{}
	for _, candidate := range candidates {
		for _, message := range candidate.Messages {
			post, err := p.API.GetPost(message.ID)
			if digestPostDeleted(post, err) {
				return nil, fmt.Errorf("%w: %s", errDigestSourceDeleted, message.ID)
			}
			if err != nil || post == nil || post.Message != message.Text {
				return nil, fmt.Errorf("source post %s changed or is unavailable: %v", message.ID, err)
			}
			refs[post.Id] = digestPostRef{ID: post.Id, ChannelID: post.ChannelId, UpdateAt: post.UpdateAt}
		}
		if candidate.Kind == "current" {
			id := strings.TrimPrefix(candidate.ID, "current:")
			post, err := p.API.GetPost(id)
			if digestPostDeleted(post, err) {
				return nil, fmt.Errorf("%w: %s", errDigestSourceDeleted, id)
			}
			if err != nil || post == nil {
				return nil, fmt.Errorf("current-information item %s is unavailable: %v", id, err)
			}
			item, parseErr := parseCurrentInfo(post.Message, siteURL, location)
			if parseErr != nil || post.Message != candidate.SourceText || item.title != candidate.Title || item.text != candidate.Text ||
				item.context != candidate.Context || item.postID != candidate.RootID {
				return nil, fmt.Errorf("current-information item %s changed while preparing the digest", id)
			}
			refs[id] = digestPostRef{ID: id, ChannelID: post.ChannelId, UpdateAt: post.UpdateAt}
		}
	}
	list := make([]digestPostRef, 0, len(refs))
	for _, ref := range refs {
		list = append(list, ref)
	}
	return list, nil
}

const digestPartProperty = "fysik_digest_part"

func (p *Plugin) findDigestPart(part *digestPart, since int64) (*model.Post, error) {
	var posts []*model.Post
	if part.PostID != "" {
		post, appErr := p.API.GetPost(part.PostID)
		if appErr != nil || post == nil {
			return nil, fmt.Errorf("load published digest post %s: %v", part.PostID, appErr)
		}
		posts = []*model.Post{post}
	} else {
		var err error
		posts, err = p.channelPosts(part.ChannelID, since)
		if err != nil {
			return nil, err
		}
	}
	var found *model.Post
	for _, post := range posts {
		if post.GetProp(digestPartProperty) != part.ID {
			continue
		}
		if found != nil || !model.IsValidId(post.Id) || post.DeleteAt != 0 || post.UserId != part.UserID ||
			post.ChannelId != part.ChannelID || post.Message != part.Message {
			return nil, fmt.Errorf("digest part %s has conflicting publication records", part.ID)
		}
		found = post
	}
	if part.PostID != "" && found == nil {
		return nil, fmt.Errorf("digest post %s no longer matches its publication record", part.PostID)
	}
	return found, nil
}

func (p *Plugin) publishRun(cadence string, state *digestState) error {
	run := state.Pending
	verify := func() error {
		config, _ := p.snapshot()
		if !config.Enabled {
			return fmt.Errorf("digest disabled before publication")
		}
		hash, err := digestContentConfigHash(config)
		if err != nil || hash != run.ConfigHash {
			return fmt.Errorf("digest configuration changed before publication")
		}
		if err := p.validateConfiguration(config); err != nil {
			return err
		}
		swedishBotID, englishBotID := p.publicationBots()
		destinations, err := digestDestinations(config, cadence)
		if err != nil {
			return err
		}
		if len(destinations) == 0 {
			return fmt.Errorf("%s digest has no configured destinations", cadence)
		}
		for _, destination := range destinations {
			if !slices.Contains(run.Destinations, destination) {
				return fmt.Errorf("digest destination changed before publication")
			}
		}
		for _, part := range run.Parts {
			valid := slices.ContainsFunc(run.Destinations, func(destination digestDestination) bool {
				return destination.ChannelID == part.ChannelID &&
					((destination.Language == "sv" && part.UserID == swedishBotID && swedishBotID != "") ||
						(destination.Language == "en" && part.UserID == englishBotID && englishBotID != ""))
			})
			if !valid {
				return fmt.Errorf("digest publication identity or destination changed")
			}
		}
		timing, err := parseDigestTiming(config)
		if err != nil {
			return err
		}
		_, maxAge := timing.window(cadence)
		if time.Since(time.UnixMilli(run.Through)) > maxAge {
			return fmt.Errorf("pending digest is too old to publish")
		}
		for _, ref := range run.References {
			post, postErr := p.API.GetPost(ref.ID)
			if digestPostDeleted(post, postErr) {
				return fmt.Errorf("%w: %s", errDigestSourceDeleted, ref.ID)
			}
			if postErr != nil || post == nil || post.UpdateAt != ref.UpdateAt || post.ChannelId != ref.ChannelID {
				return fmt.Errorf("digest source %s changed or is unavailable: %v", ref.ID, postErr)
			}
		}
		return nil
	}
	if err := verify(); err != nil {
		return p.invalidateUnpublishedRun(cadence, state, err)
	}
	for i := range run.Parts {
		part := &run.Parts[i]
		if part.Posted || part.Skipped {
			continue
		}
		if err := verify(); err != nil {
			return p.invalidateUnpublishedRun(cadence, state, err)
		}
		if part.Attempted {
			existing, err := p.findDigestPart(part, run.Through-int64(time.Hour/time.Millisecond))
			if err != nil {
				return fmt.Errorf("reconcile digest part %s: %w", part.ID, err)
			}
			if existing == nil {
				return fmt.Errorf("publication outcome for digest part %s is unknown; administrator review is required", part.ID)
			}
			part.PostID, part.Posted = existing.Id, true
		} else {
			if err := verify(); err != nil {
				return p.invalidateUnpublishedRun(cadence, state, err)
			}
			config, _ := p.snapshot()
			if !config.Enabled {
				return fmt.Errorf("digest disabled before publication")
			}
			destinations, err := digestDestinations(config, cadence)
			if err != nil {
				return err
			}
			if len(destinations) == 0 {
				return fmt.Errorf("%s digest has no configured destinations", cadence)
			}
			if !slices.ContainsFunc(destinations, func(destination digestDestination) bool {
				return destination.ChannelID == part.ChannelID
			}) {
				part.Skipped = true
			} else {
				part.Attempted = true
				if err := p.writeState(cadence, *state); err != nil {
					return err
				}
				if err := verify(); err != nil {
					part.Attempted = false
					if writeErr := p.writeState(cadence, *state); writeErr != nil {
						return fmt.Errorf("save unstarted digest part %s: %w", part.ID, writeErr)
					}
					return p.invalidateUnpublishedRun(cadence, state, err)
				}
				config, _ = p.snapshot()
				destinations, err = digestDestinations(config, cadence)
				if err != nil {
					return err
				}
				if !config.Enabled || len(destinations) == 0 {
					part.Attempted = false
					if err := p.writeState(cadence, *state); err != nil {
						return err
					}
					return fmt.Errorf("%s digest was disabled before publication", cadence)
				}
				if !slices.ContainsFunc(destinations, func(destination digestDestination) bool {
					return destination.ChannelID == part.ChannelID
				}) {
					part.Attempted, part.Skipped = false, true
					if err := p.writeState(cadence, *state); err != nil {
						return err
					}
					continue
				}
				post := &model.Post{UserId: part.UserID, ChannelId: part.ChannelID, Message: part.Message}
				post.AddProp(digestPartProperty, part.ID)
				created, createErr := p.API.CreatePost(post)
				if createErr != nil {
					return fmt.Errorf("publication outcome for digest part %s is unknown: %w", part.ID, createErr)
				}
				if created == nil || !model.IsValidId(created.Id) {
					return fmt.Errorf("publication outcome for digest part %s is unknown", part.ID)
				}
				part.PostID, part.Posted = created.Id, true
			}
		}
		if err := p.writeState(cadence, *state); err != nil {
			return err
		}
	}
	return nil
}

func (p *Plugin) invalidateUnpublishedRun(cadence string, state *digestState, reason error) error {
	config, _ := p.snapshot()
	if !config.Enabled {
		return reason
	}
	destinations, err := digestDestinations(config, cadence)
	if err != nil || len(destinations) == 0 {
		return reason
	}
	anyPosted, allPosted := false, len(state.Pending.Parts) > 0
	for i := range state.Pending.Parts {
		part := &state.Pending.Parts[i]
		if part.Skipped {
			allPosted = false
			continue
		}
		if !part.Attempted && !part.Posted {
			allPosted = false
			continue
		}
		existing, err := p.findDigestPart(part, state.Pending.Through-int64(time.Hour/time.Millisecond))
		if err != nil {
			return fmt.Errorf("cannot reconcile pending digest part %s: %w", part.ID, err)
		}
		if existing == nil {
			return fmt.Errorf("pending digest part %s has an unknown outcome and needs administrator review", part.ID)
		}
		anyPosted = true
		part.PostID, part.Posted = existing.Id, true
	}
	if allPosted {
		if err := p.writeState(cadence, *state); err != nil {
			return err
		}
		return nil
	}
	if anyPosted {
		if err := p.writeState(cadence, *state); err != nil {
			return err
		}
		return fmt.Errorf("digest was partially published and needs administrator review: %w", reason)
	}
	state.Pending = nil
	if err := p.writeState(cadence, *state); err != nil {
		return err
	}
	return fmt.Errorf("unpublished digest will be regenerated: %w", reason)
}

func splitDigest(message string, maxRunes int) ([]string, error) {
	if message == "" {
		return nil, nil
	}
	var result []string
	var current, title, section, subsection, emittedSection, emittedSubsection string
	for _, line := range strings.Split(message, "\n") {
		switch {
		case strings.HasPrefix(line, "### "):
			title = line
		case strings.HasPrefix(line, "#### "):
			section, subsection = line, ""
		case strings.HasPrefix(line, "##### "):
			subsection = line
		case line == "":
			continue
		case strings.HasPrefix(line, "*") && strings.HasSuffix(line, "*") && title != "" && section == "" && !strings.Contains(title, "\n"):
			title += "\n" + line
		case strings.HasPrefix(line, "- "):
			if title == "" || section == "" {
				return nil, fmt.Errorf("digest item has no heading")
			}
			heading := section
			if subsection != "" {
				heading += "\n\n" + subsection
			}
			sectionChanged := section != emittedSection
			// Each section heading is emitted once; follow-up posts only repeat it when a new section starts.
			var lead string
			switch {
			case sectionChanged:
				lead = "\n\n" + heading
			case subsection != emittedSubsection:
				lead = "\n\n" + subsection
			}
			emittedSection, emittedSubsection = section, subsection
			if current == "" {
				if len(result) == 0 {
					current = title
					lead = "\n\n" + heading
				} else {
					lead = ""
					if subsection != "" {
						lead = subsection
					}
				}
			}
			if utf8.RuneCountInString(current+lead+"\n"+line) > maxRunes && strings.Contains(current, "\n- ") {
				result = append(result, current)
				current = ""
				lead = ""
				if subsection != "" {
					lead = subsection
				}
			}
			current += lead
			if utf8.RuneCountInString(current+"\n"+line) > maxRunes {
				return nil, fmt.Errorf("a digest item exceeds the Mattermost post size limit")
			}
			current += "\n" + line
		default:
			return nil, fmt.Errorf("unexpected digest output format")
		}
	}
	if strings.TrimSpace(current) != "" {
		result = append(result, strings.TrimSpace(current))
	}
	return result, nil
}
