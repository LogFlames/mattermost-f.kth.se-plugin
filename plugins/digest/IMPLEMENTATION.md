# Dagblad implementation

Administrator-facing behavior and configuration are in the
[README](README.md). This file records design decisions and internals.

## Code layout

- `server/main.go`: configuration loading and validation, bot setup.
- `server/worker.go`, `server/schedule.go`: the background worker, slot
  calculation, generation and publication state machine.
- `server/collection.go`, `server/digest.go`: collecting recent posts and
  curated items, thread grouping, coverage windows.
- `server/current_info.go`, `server/feedback.go`: parsing curated items and the
  bot's feedback replies.
- `server/generation.go`: Mistral request contract, response validation and
  rendering.
- `server/digestformat`: splits rendered digests into Mattermost-sized posts
  without API or state access.
- `server/admin_dashboard.go`: the admin dashboard endpoints (test digest,
  coverage reset). The dashboard webapp only calls these; authorization
  (`manage_system`) and execution stay in this plugin.
- `server/admin_status.go`: the admin dashboard status report.

## Scheduling and coverage

The worker owns cadence, recovery and publication. Each cadence (daily,
weekly) has its own persisted state: the last published slot, the coverage
checkpoint (`Through`), a reserved generation slot, and at most one pending
run.

- When a cadence first runs, the state is initialized to the latest slot and
  `Through` is set to the current time, so nothing is published until the next
  slot. A coverage reset instead sets `Through` to now minus the initial
  look-back and clears the slot. Test digests always use the initial
  look-back and never touch state.
- Generation starts at slot minus the lead time. The generated run is stored
  as pending and posted when the slot arrives, so prepared content is never
  published early.
- A slot whose generation starts more than the grace period late is skipped
  and reported; coverage is unchanged so its posts go into the next digest.
- Coverage that would reach further back than the maximum catch-up age is
  clamped and reported, rather than silently presented as complete.
- Before calling Mistral the worker reserves the generation slot. If
  generation fails, or the server restarts during generation, the slot stays
  reserved and the next attempt is the next scheduled slot, keeping the old
  checkpoint. Cancellation by deactivation releases the reservation so the
  slot can still be retried.
- Pending work does not run while the feature is disabled or while a cadence
  has no destinations.

## Generation

- Recent candidates are grouped by thread: a root qualifies when posted in the
  window; a reply qualifies only with an actual `@channel` mention (code
  blocks are ignored). Qualifying replies bring an older root back, and the
  root and recent qualifying replies are sent together for context. Bot posts
  are excluded.
- Each language is generated separately from its own sources; curated items
  are shared by both. Curated items are not filtered for relevance, only for
  currentness.
- Candidates are sent in batches bounded by the maximum prompt size. Mistral
  returns a verdict (`current`, `outdated`, `uncertain`, `irrelevant`) per
  candidate, and for recent posts a category, rank and optional `reminder_of`,
  plus a short introduction in the target language. Outdated and irrelevant
  items are dropped; uncertain items are kept. A reminder whose original is in
  the same batch is dropped, so reminders are deduplicated only within a
  batch. Unknown categories fall back to miscellaneous; empty categories are
  omitted.
- The response contract and formatting rules are a fixed prefix added by the
  plugin, so administrators can edit prompts without breaking parsing. Source
  text is usually already in the target language; Mistral is told to translate
  only details needed from other-language messages. The dictionary is
  appended with a short usage heading to every language's system prompt.
- Responses must be JSON; a single surrounding JSON code fence is accepted.
  An invalid response is retried once for the affected batch (an extra
  Mistral request); a second failure, or unavailable required context, fails
  the run instead of producing a partial digest.
- Digest text is rendered by the plugin with links built from SiteURL; special
  mentions in generated text are neutralized.

## Curated items

The current-information channel is read in full on each cycle. Posting, editing
or deleting a root post there wakes the worker so feedback replies stay
current. Feedback replies are posted by the Swedish publication bot and
identified by a post property, so they are updated in place. Linked posts are
read through the server API regardless of channel type, which is why a link
into a private channel can be summarized even if some readers cannot open it.

## Publication and recovery

Each pending run records its parts, destinations, publishing bot, source
references (post ID, channel, update time) and a hash of the content-relevant
configuration.

- Before each unpublished part is posted, the run is verified: the feature is
  enabled, the configuration hash and destinations match, the bots are
  unchanged, the run is within the maximum catch-up age, and every source post
  is unchanged. An invalid run with no published parts is discarded and
  regenerated on the next cycle (deleted sources are then omitted). A run with
  some parts already published is kept and reported for administrator review
  rather than silently completed or duplicated; it blocks the cadence.
- Each part carries a unique property. Before posting a part whose earlier
  outcome is unknown, the worker searches the destination for a post with
  that property and records it if found. If the lookup fails, the part is not
  posted on that cycle.
- The same lookup runs before dropping a part whose destination was removed
  from configuration: a found post is recorded as published, and only parts
  confirmed unpublished are dropped.
- Coverage advances only after every part is recorded or dropped. Pending
  runs older than the grace period are discarded if nothing was posted,
  completed if everything was, and otherwise reported as partial.

## Admin dashboard

Test previews are stored in the KV store for five minutes, bound to the
requesting user, and consumed on publication so a preview cannot be posted
twice. They are revalidated against current sources and configuration before
publishing. Coverage reset holds the digest worker's cluster mutex and refuses
to run while either cadence has a pending run; it never clears pending or
partially published work.

### Status page

`server/admin_status.go` serves `GET /admin/status` (system admins, also while
the feature is off) from configuration and the two `digest_state_*` keys only:
configuration validity, the feature switch, whether the Mistral API key and
model are set, per cadence the destination count, next slot and the pending
run (warning when older than the grace period, or when a reserved generation
slot passed without producing a run), and the reporting channels.
