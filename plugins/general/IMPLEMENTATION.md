# General implementation

## Bots

- `f.kth.se-general-bot` is owned by the plugin. It posts error and audit
  reports and is the sender of moderator reminders and `/mass_add` results
  (both ephemeral, so it needs no channel membership).
- `moderator-bot` and `reactions` are created with `bot.EnsureAllowExisting`:
  an existing active bot with that username, including one owned by a user or
  another plugin, is reused unmodified. `reactions` exists so `@reactions`
  appears in mention autocomplete; `moderator-bot` is kept as a named bot
  account but reminders are sent as `f.kth.se-general-bot`.

## Message filters

`MessageWillBePosted` and `MessageWillBeUpdated` share one filter that is
skipped in the configured error and audit channels:

1. Text emoticons: regexes derived from Mattermost mobile's emoticon list
   match emoticons bounded by whitespace or the message ends, and a zero-width
   space is inserted after the first character (`>:(` gets two).
2. `@reactions`: only in replies whose message starts with `@reactions`
   followed by a non-word character. The prefix is replaced with a Markdown
   link labelled "@Alla som har reagerat" whose target lists the reactors'
   `@username` mentions. Reactor lookup failures are reported; the post is
   left unchanged if no reactor resolves.

Moderator reminders run in `MessageHasBeenPosted` for top-level, non-bot posts
in configured channels; messages starting with `#` but not `######` count as
titled.

## Onboarding

`UserHasBeenCreated` maps the selected methods to Mattermost `AuthService`
values (`email` is the empty service) and adds the user to each configured team
via `internal/onboarding`, in order. The enable check is repeated before each
team, so disabling stops an in-progress run. There is no durable queue: a
failure is reported once and partial memberships are kept.

## Reaction channel joins

The webapp uses the shared emoji selector for multiple reaction names. It offers
custom-emoji search and previews, permits typed standard or not-yet-created
`:name:` values, and preserves the existing colon-formatted configuration.

Rules are normalized and, while the feature is enabled, validated in
`OnConfigurationChange`. On `ReactionHasBeenAdded`, each destination channel is
handled once per reaction; existing members are skipped, and an add error is
reported only if the user is still not a member afterwards. Successful joins
are audited.

## Commands and dashboard

- `/team` and `/member` call `CreateTeamMember`/`DeleteTeamMember`. `/team
  join` only accepts teams with `AllowOpenInvite`; `/member` checks
  `add_user_to_team` or `remove_user_from_team` on the target team (the
  autocomplete text says "team admins only", but the actual requirement is
  that permission).
- `/mass_add` pages through team members (100 per page), skipping the caller
  and deactivated users, and stops early if the feature is disabled.
- The Admin dashboard's **Add team members** action is served by
  `server/admin_dashboard.go` through `internal/dashboard`; the dashboard
  plugin itself is webapp-only. Dashboard executions are serialized by an
  in-process lock.
- **Switch Town Square** and **Change team URL** (`server/admin_actions.go`)
  use the shared preview/execute flow. The switch renames the current
  `town-square` first (channel names are unique per team), then the target;
  if the second rename fails, the first is reverted. Plugin `UpdateChannel`
  bypasses the REST guard against renaming `town-square` but still runs
  `ChannelWillBeUpdated` hooks. Members are then added with
  `AddUserToChannel`; guests are skipped because Mattermost does not add
  guests to Town Square on team join.
- **Reaction channel backfill** (`reaction_backfill`, param `rule` = 1-based
  entry or `all`) lists reactions with `GetReactions` and previews missing
  channel members, skipping bots and deactivated users and warning about
  users outside the channel's team (the live hook does not add team members
  either). Apply uses `joinReactionChannel`, shared with the
  `ReactionHasBeenAdded` hook. Options include `reaction_rules` with post IDs,
  emoji and channel names only.
- The dashboard status (`dashboardStatus`) is built from the loaded
  configuration; the plugin has no durable KV work to report.
- **Search posts** (`server/post_search.go`) is a read-only
  `/admin/post-search` route outside the preview flow. It pages each channel
  newest-first with `GetPostsForChannel`/`GetPostsBefore`, skips system
  messages, and stops a channel once its posts are older than the 100th
  newest match. The search times out after two minutes and returns partial
  results. The dashboard picks teams and channels with the shared System
  Console team and channel inputs, which search every team and channel
  (including private channels the admin is not in) through the REST API.

## Webapp

- Team leave cleanup handles the `leave_team` WebSocket event for the current
  user, checks the plugin's `/status` endpoint, then dispatches Mattermost's
  `LEAVE_CHANNEL` actions for that team's channels and clears stale post-order
  lists (the native handler clears posts for all known channels).
- Interface fixes remove specific declarations from Mattermost's loaded
  stylesheets and restore them when disabled. They cannot restore a declaration
  already missing from the served stylesheet. The server broadcasts an
  `interface_fixes_changed` event when either setting changes.

## Reporting

Errors use `internal/reporting.Reporter.Error`: identifiers, entry numbers,
and HTTP status in the channel; full errors in the server log; identical
reports are suppressed for a minute. `reporting.Debug` logs `/mass_add` and
`@reactions` diagnostics.

## Code layout

`server/` has one file per feature (`onboarding.go`, `reaction_channels.go`,
`team_command.go`, `member_command.go`, `mass_add.go`, `moderator.go`,
`reactions.go`, `emoji.go`, `interface_fixes.go`, `admin_dashboard.go`);
`webapp/src/` contains the settings, team leave cleanup, and interface fixes.
