package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

type fakeCompletion func(string, string) (string, error)

func (f fakeCompletion) Complete(_ context.Context, system, user string) (string, error) {
	return f(system, user)
}

func TestBuildDigestSystemPromptAppendsDictionaryForAllLanguages(t *testing.T) {
	const prompt = "system"
	for _, test := range []struct {
		name, dictionary, want string
	}{
		{name: "omitted", want: prompt},
		{name: "blank", dictionary: " \n\t", want: prompt},
		{name: "provided", dictionary: "Chapter | Chapter", want: "system\n\n" + digestGlossaryHeading + "\nChapter | Chapter"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := buildDigestSystemPrompt(prompt, test.dictionary); got != test.want {
				t.Fatalf("got %q, want %q", got, test.want)
			}
		})
	}
}

func TestGenerateDigestRejectsMissingResults(t *testing.T) {
	client := fakeCompletion(func(_, _ string) (string, error) { return `{"items":[]}`, nil })
	_, err := generateDigest(context.Background(), client, "system", "user", []digestCandidate{{ID: "post:1"}}, "daily", []string{"sv", "en"}, time.Now(), 1000)
	if err == nil {
		t.Fatal("incomplete model result was accepted")
	}
}

func TestGenerateDigestAcceptsFencedCompletion(t *testing.T) {
	client := fakeCompletion(func(_, _ string) (string, error) {
		return "```json\n" + `{"items":[{"id":"1","verdict":"current","category":"misc","rank":1,"en":{"title":"Title","text":"Summary"}}]}` + "\n```", nil
	})
	results, err := generateDigest(context.Background(), client, "system", "user", []digestCandidate{{ID: "post:1"}}, "daily", []string{"en"}, time.Now(), 1000)
	if err != nil || len(results) != 1 || results[0].EN.Text != "Summary" {
		t.Fatalf("unexpected result: %+v, %v", results, err)
	}
}

func TestGenerateDigestRetriesMalformedJSON(t *testing.T) {
	candidates := []digestCandidate{{ID: "post:1", Kind: "recent"}}
	valid := `{"items":[{"id":"1","verdict":"current","category":"misc","en":{"title":"Title","text":"Summary"}}]}`
	for _, test := range []struct {
		name        string
		responses   []string
		clientError error
		wantCalls   int
		wantError   string
	}{
		{name: "recovers", responses: []string{`{"items":[{} invalid]}`, valid}, wantCalls: 2},
		{name: "truncated", responses: []string{`{"items":[`, valid}, wantCalls: 2},
		{name: "still malformed", responses: []string{`{"items":[invalid]}`, `{"items":[invalid]}`}, wantCalls: 2, wantError: "invalid after 2 attempts"},
		{name: "invalid contract", responses: []string{`{"items":[]}`, `{"items":[]}`}, wantCalls: 2, wantError: "omitted candidates"},
		{name: "wrong id recovers", responses: []string{`{"items":[{"id":"post:1","verdict":"outdated"}]}`, valid}, wantCalls: 2},
		{name: "client error", clientError: errors.New("request failed"), wantCalls: 1, wantError: "request failed"},
	} {
		t.Run(test.name, func(t *testing.T) {
			calls := 0
			client := fakeCompletion(func(system, _ string) (string, error) {
				calls++
				if calls > 1 && !strings.Contains(system, "previous response was invalid") {
					t.Error("retry omitted the correction instruction")
				}
				if test.clientError != nil {
					return "", test.clientError
				}
				if calls > len(test.responses) {
					t.Fatal("unexpected extra request")
				}
				return test.responses[calls-1], nil
			})
			results, err := generateDigest(context.Background(), client, "system", "user", candidates, "weekly", []string{"en"}, time.Now(), 1000)
			if calls != test.wantCalls {
				t.Fatalf("got %d calls, want %d", calls, test.wantCalls)
			}
			if test.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantError) {
					t.Fatalf("got error %v, want %q", err, test.wantError)
				}
			} else if err != nil || len(results) != 1 || results[0].EN.Text != "Summary" {
				t.Fatalf("unexpected result: %+v, %v", results, err)
			}
		})
	}
}

func TestGenerateDigestRetriesAtMostOncePerBatch(t *testing.T) {
	candidates := []digestCandidate{{ID: "post:1", Kind: "recent", Text: "first"}, {ID: "post:2", Kind: "recent", Text: "second"}}
	encoded, err := json.Marshal(digestPromptCandidate{ID: "1", Kind: "recent", Text: "second"})
	if err != nil {
		t.Fatal(err)
	}
	for _, failSecond := range []bool{false, true} {
		t.Run(fmt.Sprintf("failSecond=%t", failSecond), func(t *testing.T) {
			calls := map[string]int{}
			client := fakeCompletion(func(_, user string) (string, error) {
				id := "post:1"
				if strings.Contains(user, `"second"`) {
					id = "post:2"
				}
				calls[id]++
				if calls[id] == 1 || failSecond && id == "post:2" {
					return `{"items":[invalid]}`, nil
				}
				return `{"items":[{"id":"1","verdict":"outdated"}]}`, nil
			})
			results, err := generateDigest(context.Background(), client, "system", "user", candidates, "daily", []string{"en"}, time.Now(), len(encoded))
			if calls["post:1"] != 2 || calls["post:2"] != 2 {
				t.Fatalf("unexpected calls per batch: %v", calls)
			}
			if failSecond {
				if err == nil || results != nil {
					t.Fatalf("failed batch returned partial results: %+v, %v", results, err)
				}
			} else if err != nil || len(results) != 2 || results[0].ID != "post:1" || results[1].ID != "post:2" {
				t.Fatalf("unexpected results: %+v, %v", results, err)
			}
		})
	}
}

func TestGenerateDigestUsesShortIDsAndRestoresReminderReferences(t *testing.T) {
	candidates := []digestCandidate{
		{ID: "post:root-id", Kind: "recent", Messages: []digestMessage{{ID: "root-id", Text: "Original"}, {ID: "reply-id", Text: "Update"}}},
		{ID: "current:curated-id", Kind: "current", Text: "Curated"},
	}
	client := fakeCompletion(func(_, user string) (string, error) {
		_, input, ok := strings.Cut(user, "\n")
		var payload struct {
			Candidates []digestPromptCandidate `json:"candidates"`
		}
		if !ok || json.Unmarshal([]byte(input), &payload) != nil || len(payload.Candidates) != 2 {
			t.Fatalf("invalid input: %s", user)
		}
		if payload.Candidates[0].ID != "1" || payload.Candidates[1].ID != "2" ||
			len(payload.Candidates[0].Messages) != 2 || payload.Candidates[0].Messages[1].Text != "Update" ||
			strings.Contains(input, "root-id") || strings.Contains(input, "reply-id") || strings.Contains(input, "curated-id") {
			t.Fatalf("unexpected model input: %s", input)
		}
		return `{"items":[{"id":"2","verdict":"current","en":{"title":"Curated","text":"Text"}},{"id":"1","verdict":"current","category":"reminders","reminder_of":"2","en":{"title":"Reminder","text":"Text"}}]}`, nil
	})
	results, err := generateDigest(context.Background(), client, "system", "user", candidates, "weekly", []string{"en"}, time.Now(), 10000)
	if err != nil || len(results) != 2 || results[0].ID != "current:curated-id" ||
		results[1].ID != "post:root-id" || results[1].ReminderOf != "current:curated-id" ||
		candidates[0].ID != "post:root-id" || candidates[0].Messages[0].ID != "root-id" {
		t.Fatalf("unexpected mapped results: %+v, %v", results, err)
	}
}

func TestGenerateDigestRetriesInvalidReferencesAndRejectsDuplicateCandidates(t *testing.T) {
	candidates := []digestCandidate{{ID: "post:a", Kind: "recent"}, {ID: "post:b", Kind: "recent"}}
	calls := 0
	client := fakeCompletion(func(_, _ string) (string, error) {
		calls++
		ref := "3"
		if calls == 2 {
			ref = "2"
		}
		return fmt.Sprintf(`{"items":[{"id":"1","verdict":"current","category":"reminders","reminder_of":%q,"en":{"title":"A","text":"Text"}},{"id":"2","verdict":"outdated"}]}`, ref), nil
	})
	results, err := generateDigest(context.Background(), client, "system", "user", candidates, "daily", []string{"en"}, time.Now(), 1000)
	if err != nil || calls != 2 || len(results) != 2 || results[0].ReminderOf != "post:b" {
		t.Fatalf("unexpected result: %+v, calls=%d, error=%v", results, calls, err)
	}
	candidates[1].ID = candidates[0].ID
	_, err = generateDigest(context.Background(), client, "system", "user", candidates, "daily", []string{"en"}, time.Now(), 100)
	if err == nil || calls != 2 {
		t.Fatalf("duplicate input was not rejected before calling the model: calls=%d, error=%v", calls, err)
	}
}

func TestGenerateDigestRechecksDestinationsBeforeRetry(t *testing.T) {
	p, _, _ := testDigestPlugin(t)
	destinations, err := digestDestinations(p.config, "daily")
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	client := enabledDigestClient{plugin: p, cadence: "daily", destinations: destinations, client: fakeCompletion(func(_, _ string) (string, error) {
		calls++
		p.config.Enabled = false
		return `{"items":[invalid]}`, nil
	})}
	_, err = generateDigest(context.Background(), client, "system", "user", []digestCandidate{{ID: "post:1"}}, "daily", []string{"en"}, time.Now(), 1000)
	if err == nil || !strings.Contains(err.Error(), "digest disabled") || calls != 1 {
		t.Fatalf("disabled digest retried: calls=%d, error=%v", calls, err)
	}
}

func TestGenerateDigestRequestsAndValidatesOnlySelectedLanguages(t *testing.T) {
	candidates := []digestCandidate{{ID: "post:1"}}
	swedishOnly := `{"items":[{"id":"1","verdict":"current","category":"misc","rank":1,"sv":{"title":"Hej","text":"Text"}}]}`
	client := fakeCompletion(func(system, _ string) (string, error) {
		if !strings.Contains(system, `"sv":{"title"`) || strings.Contains(system, `"en":{"title"`) {
			t.Errorf("unexpected response contract: %s", system)
		}
		return swedishOnly, nil
	})
	if _, err := generateDigest(context.Background(), client, "system", "user", candidates, "daily", []string{"sv"}, time.Now(), 1000); err != nil {
		t.Fatal(err)
	}
	if _, err := parseDigestResponse(swedishOnly, []digestCandidate{{ID: "1"}}, []string{"sv", "en"}); err == nil {
		t.Fatal("a missing requested language must fail validation")
	}
	bilingual := fakeCompletion(func(system, _ string) (string, error) {
		if !strings.Contains(system, `"sv":{"title"`) || !strings.Contains(system, `"en":{"title"`) {
			t.Errorf("missing language in response contract: %s", system)
		}
		return `{"items":[{"id":"1","verdict":"current","category":"misc","rank":1,"sv":{"title":"Hej","text":"Text"},"en":{"title":"Hi","text":"Text"}}]}`, nil
	})
	if _, err := generateDigest(context.Background(), bilingual, "system", "user", candidates, "weekly", []string{"sv", "en"}, time.Now(), 1000); err != nil {
		t.Fatal(err)
	}
}

func TestGenerateDigestProvidesCompanyCategoryGuidance(t *testing.T) {
	client := fakeCompletion(func(system, _ string) (string, error) {
		for _, guidance := range []string{
			"events with or by companies and all company or business recruiting and opportunities",
			"Ericsson summer internship",
			"recruiting outside industry, including chapter positions and committees",
			"prefer over events and recruiting",
		} {
			if !strings.Contains(system, guidance) {
				t.Errorf("missing company category guidance %q", guidance)
			}
		}
		return `{"items":[{"id":"1","verdict":"current","category":"industry","rank":1,"en":{"title":"Internship","text":"Apply for a summer internship."}}]}`, nil
	})
	_, err := generateDigest(context.Background(), client, "system", "user", []digestCandidate{{ID: "post:1", Kind: "recent"}}, "daily", []string{"en"}, time.Now(), 1000)
	if err != nil {
		t.Fatal(err)
	}
}

func TestGenerateDigestRequestsBriefIntroductions(t *testing.T) {
	client := fakeCompletion(func(system, _ string) (string, error) {
		for _, instruction := range []string{
			"one or two short sentences",
			"engaging introduction",
			"date, time, place or deadline",
			"Leave other details to the post",
		} {
			if !strings.Contains(system, instruction) {
				t.Errorf("missing summary instruction %q", instruction)
			}
		}
		return `{"items":[{"id":"1","verdict":"current","category":"events","rank":1,"en":{"title":"Meeting","text":"Join the meeting on Wednesday at noon."}}]}`, nil
	})
	_, err := generateDigest(context.Background(), client, "custom system prompt", "custom user prompt", []digestCandidate{{ID: "post:1", Kind: "recent"}}, "daily", []string{"en"}, time.Now(), 1000)
	if err != nil {
		t.Fatal(err)
	}
}

func TestGenerateDigestRanksRelatedSeriesTogether(t *testing.T) {
	client := fakeCompletion(func(system, _ string) (string, error) {
		for _, instruction := range []string{
			"consecutive ranks",
			"Keep parts of a numbered or continuing series together",
			`"FANatiker pt. 1" before "FANatiker pt. 2"`,
		} {
			if !strings.Contains(system, instruction) {
				t.Errorf("missing series ranking instruction %q", instruction)
			}
		}
		return `{"items":[{"id":"1","verdict":"current","category":"misc","rank":1,"en":{"title":"FANatiker pt. 1","text":"Part one."}},{"id":"2","verdict":"current","category":"misc","rank":2,"en":{"title":"FANatiker pt. 2","text":"Part two."}}]}`, nil
	})
	candidates := []digestCandidate{
		{ID: "post:1", Kind: "recent"},
		{ID: "post:2", Kind: "recent"},
	}
	if _, err := generateDigest(context.Background(), client, "custom system prompt", "custom user prompt", candidates, "daily", []string{"en"}, time.Now(), 1000); err != nil {
		t.Fatal(err)
	}
}

func TestChangedDestinationsStopMistralRequests(t *testing.T) {
	p, _, _ := testDigestPlugin(t)
	destinations, err := digestDestinations(p.config, "daily")
	if err != nil {
		t.Fatal(err)
	}
	p.config.DailyEN = ""
	called := false
	client := enabledDigestClient{plugin: p, cadence: "daily", destinations: destinations, client: fakeCompletion(func(_, _ string) (string, error) {
		called = true
		return "", nil
	})}
	if _, err := client.Complete(context.Background(), "system", "user"); err == nil || called {
		t.Fatal("a disabled destination must prevent stale Mistral requests")
	}
}

func TestDisabledDigestDoesNotCallMistral(t *testing.T) {
	p, _, _ := testDigestPlugin(t)
	p.config.Enabled = false
	called := false
	client := enabledDigestClient{plugin: p, client: fakeCompletion(func(_, _ string) (string, error) {
		called = true
		return "", nil
	})}
	if _, err := client.Complete(context.Background(), "system", "user"); err == nil || called {
		t.Fatal("disabled digest must not make a Mistral request")
	}
}

func TestRenderDigestControlsLinksAndNeutralizesMentions(t *testing.T) {
	rootID := strings.Repeat("a", 26)
	replyID := strings.Repeat("b", 26)
	item := digestCandidate{ID: "post:" + rootID, Kind: "recent", TeamName: "team", RootID: rootID, ReplyIDs: []string{replyID}}
	result := digestResult{ID: item.ID, Verdict: "current", EN: digestTranslation{Title: "@channel hello", Text: "Details [unsafe](https://evil.example) and www.example.org ftp://localhost"}}
	output, err := renderDigest("https://chat.example", "daily", "en", time.Now(), []digestCandidate{item}, []digestResult{result})
	if err != nil || !strings.Contains(output, "https://chat.example/team/pl/"+rootID) ||
		!strings.Contains(output, "https://chat.example/team/pl/"+replyID) || strings.Contains(output, "@channel") ||
		!strings.Contains(output, "\\[unsafe\\]\\(https:\u200b//evil.\u200bexample\\)") ||
		strings.Contains(output, "www.example.org") || strings.Contains(output, "ftp://localhost") {
		t.Fatalf("unexpected rendered digest %q: %v", output, err)
	}
}

func TestRenderDigestUsesCompactLocalizedHeadings(t *testing.T) {
	item := digestCandidate{ID: "post:1", Kind: "current"}
	result := digestResult{
		ID:      item.ID,
		Verdict: "current",
		SV:      digestTranslation{Title: "Svensk titel", Text: "Svensk text"},
		EN:      digestTranslation{Title: "English title", Text: "English text"},
	}
	for _, test := range []struct {
		cadence, language, title, warning, section string
	}{
		{"daily", "sv", "Dagbladet", "Den här informationen är sammanfattad av AI och kan vara felaktig eller inaktuell.", "Aktuell information"},
		{"daily", "en", "Daily brief", "This information is AI-summarized and may be incorrect or outdated.", "Current information"},
		{"weekly", "sv", "Veckobladet", "Den här informationen är sammanfattad av AI och kan vara felaktig eller inaktuell.", "Aktuell information"},
		{"weekly", "en", "Weekly brief", "This information is AI-summarized and may be incorrect or outdated.", "Current information"},
	} {
		t.Run(test.cadence+"/"+test.language, func(t *testing.T) {
			output, err := renderDigest("https://chat.example", test.cadence, test.language, time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC), []digestCandidate{item}, []digestResult{result})
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(output, "### "+test.title+" · 2026-12-07\n*"+test.warning+"*\n") ||
				!strings.Contains(output, "#### "+test.section) {
				t.Fatalf("unexpected headings in digest: %q", output)
			}
		})
	}
}

func TestGenerateAndRenderDigestExcludesIrrelevantPosts(t *testing.T) {
	candidates := []digestCandidate{
		{ID: "post:lost", Kind: "recent"},
		{ID: "post:party", Kind: "recent"},
	}
	client := fakeCompletion(func(system, _ string) (string, error) {
		if !strings.Contains(system, "irrelevant") {
			t.Error("response contract does not allow an irrelevant verdict")
		}
		return `{"items":[{"id":"1","verdict":"irrelevant","en":{"title":"Lost backpack","text":"Has someone seen it?"}},{"id":"2","verdict":"current","category":"misc","rank":1,"en":{"title":"Party","text":"Next Saturday"}}]}`, nil
	})
	results, err := generateDigest(context.Background(), client, "system", "user", candidates, "daily", []string{"en"}, time.Now(), 1000)
	if err != nil {
		t.Fatal(err)
	}
	output, err := renderDigest("https://chat.example", "daily", "en", time.Now(), candidates, results)
	if err != nil || !strings.Contains(output, "Party") || !strings.Contains(output, "Next Saturday") || strings.Contains(output, "Lost backpack") {
		t.Fatalf("unexpected rendered digest %q: %v", output, err)
	}
	output, err = renderDigest("https://chat.example", "daily", "en", time.Now(), candidates[:1], results[:1])
	if err != nil || output != "" {
		t.Fatalf("irrelevant-only digest should be empty, got %q: %v", output, err)
	}
}

func TestRenderDigestGroupsSortsAndDropsCoveredReminders(t *testing.T) {
	candidates := []digestCandidate{
		{ID: "post:a", Kind: "recent"}, {ID: "post:b", Kind: "recent"}, {ID: "post:c", Kind: "recent"},
		{ID: "post:d", Kind: "recent"}, {ID: "post:e", Kind: "recent"}, {ID: "post:f", Kind: "recent"},
	}
	tr := func(title string) digestTranslation { return digestTranslation{Title: title, Text: "Text"} }
	results := []digestResult{
		{ID: "post:a", Verdict: "current", Category: "events", Rank: 2, SV: tr("Andra")},
		{ID: "post:b", Verdict: "current", Category: "events", Rank: 1, SV: tr("Första")},
		{ID: "post:c", Verdict: "current", Category: "reminders", Rank: 1, ReminderOf: "post:b", SV: tr("Påminnelse täckt")},
		{ID: "post:d", Verdict: "current", Category: "reminders", Rank: 2, ReminderOf: "post:missing", SV: tr("Påminnelse kvar")},
		{ID: "post:e", Verdict: "current", Category: "industry", Rank: 1, SV: tr("Företag")},
		{ID: "post:f", Verdict: "current", Category: "studies", Rank: 1, SV: tr("Kurs")},
	}
	out, err := renderDigest("https://chat.example", "daily", "sv", time.Now(), candidates, results)
	if err != nil {
		t.Fatal(err)
	}
	order := []string{"Studier", "Kurs", "Evenemang", "Första", "Andra", "Näringsliv", "Företag", "Påminnelser", "Påminnelse kvar"}
	last := -1
	for _, want := range order {
		i := strings.Index(out, want)
		if i <= last {
			t.Fatalf("%q out of order or missing in %q", want, out)
		}
		last = i
	}
	if strings.Contains(out, "Påminnelse täckt") || strings.Contains(out, "Övrigt") {
		t.Fatalf("unexpected content: %q", out)
	}
}
