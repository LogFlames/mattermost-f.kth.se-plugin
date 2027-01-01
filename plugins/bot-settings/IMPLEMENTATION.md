# Implementation

## Ownership

This independently deployed plugin owns only configuration and settings reads.
It has no workers, KV state, tokens, account provisioning, or publishing logic.
Mattermost's plugin enablement is the only master switch.

`server/websitepublisher` owns the website publisher's schema and validation.
`internal/botsettings` provides consumer-specific authenticated HTTP routes,
active-bot validation, and paginated permission resolution. Frontend controls
reuse the shared matrix/select factories, including searchable group inputs.

## Configuration

- `WebsitePublisherBotID`: existing active bot's user ID; initially unset.
- `WebsitePublisherChannels`: `{channel_id, language}` rows. IDs are unique;
  language is `sv` or `en`. No redundant channel name is configured or returned.
- `WebsitePublisherCommittees`: `{key, emoji, email, name_sv, name_en,
  featured_media, users, groups}` rows. Keys and emoji names are unique. Keys
  use lowercase letters/digits, underscores and hyphens
  (starting with a letter/digit). Emoji names omit colons and must be valid
  system or custom emoji names; they are normalized to lowercase.
  Contact emails are plain addresses; both names are
  nonempty. Media IDs are positive JavaScript-safe integers.
  WP usernames and auth tokens are stored exclusively
  by the external bot, not in this plugin's configuration or state.
  The matrix puts the key, authorized users, and authorized groups on its first
  line; the remaining publishing metadata is on a second line. Shared matrix
  fields support `breakAfter: true` for this layout.
  Publishing emoji use the shared input, which searches custom emoji with image
  previews and accepts manually entered system or not-yet-created names.
  Selection stores the emoji name without colons, preserving the bot response
  contract; unexpected lookup failures preserve names and show an error.
- `WebsitePublisherGlobalUsers`, `WebsitePublisherGlobalGroups`: explicit IDs
  added to each committee's permissions. Permissions may be empty.
- `ErrorChannelID`: optional error reports, excluded from bot responses.

The supplied legacy data is not embedded. There are no prepopulated committee
rows or role-name assumptions: choose any users/groups globally or per committee.
The global selectors replace the repeated common-role unions from the original
`AUTHENTICATED_USERS` mapping.

Validation runs on configuration load as well as in the matrix UI. Empty
configuration can activate safely; incomplete or duplicate rows are rejected.
Successful loads publish detached, immutable snapshots under a process-local
read/write lock. Invalid loads clear the active snapshot and leave the settings
endpoint unavailable until corrected; the plugin remains active so the settings
can be repaired. Mattermost logs the configuration error.

## HTTP contract

Fetch on every external publishing request:

```http
GET /plugins/se.fysiksektionen.mattermost.bot-settings/bots/website-publisher/settings
Authorization: Bearer <existing bot token>
```

Mattermost authenticates the request and supplies its trusted
`Mattermost-User-ID` header. The plugin does not parse tokens or accept user IDs
from request parameters. It compares the authenticated ID with the snapshot's
configured bot ID and verifies the bot user/account remain active.

The response is `application/json` with `Cache-Control: no-store`:

```json
{
  "schema_version": 1,
  "channels": [],
  "global_permissions": {
    "users": [],
    "groups": [],
    "resolved_users": []
  },
  "committees": []
}
```

Each channel contains only `channel_id` and `language`.
Each committee contains `key`, `emoji`, `email`, `name_sv`, `name_en`,
`featured_media`, `users`, `groups`, and `authenticated_users`.
`users`/`groups` are configured IDs; `resolved_users` is the global users plus
current group members. `authenticated_users` combines global permissions,
committee users, and committee group members. All ID lists are sorted and
deduplicated; empty collections are arrays, never null. The response contains no
tokens, user profile details, or reporting configuration.

The original POSTABLE_CHANNELS/LANG and committee maps are represented by the
channel/committee rows. The external client should use the channel ID to select
its language and the emoji to select a committee; it should enforce the returned
`authenticated_users` before publishing. There is no legacy uppercase-map route.

| Status | Meaning |
|---|---|
| 401 | Missing authenticated identity |
| 403 | Identity is not the configured bot |
| 404 | Unknown route |
| 405 | Unsupported method (`Allow: GET`) |
| 503 | Configuration invalid/unavailable, or bot not configured or no longer active/available |
| 500 | Permission resolution or response encoding failed |

Errors return `{"error":"safe message"}` without partial settings or raw API
diagnostics. Operational failures go through this plugin's reporting reporter;
group failures include safe group-ID context. Error-channel posting uses only
the existing selected bot, never a newly created reporting bot. Reads are not
audited individually.

## Membership resolution

Every request creates a new resolver. It looks up each distinct selected group,
rejects missing/archived groups, and pages members in batches of 200. Deleted/
deactivated member users are excluded. Explicit user selections are retained as
configured; the bot's publishing operation remains responsible for other
feature-specific authorization checks.

A group used by multiple committees is resolved once within that request, never
cached across requests. API errors, invalid member results, or cancellation fail
the complete response. Membership reflects Mattermost at fetch time, not an
upstream directory before Mattermost synchronizes it; it is not an atomic
snapshot of concurrent membership changes.

Group selectors search non-archived Mattermost groups using Redux group actions
and save IDs rather than mutable names. Search errors are visible. Failed
saved-group hydration preserves IDs and displays a warning, allowing deliberate
removal without silently losing permissions. Group availability is subject to
Mattermost server features/licensing and administrator permissions.

## Adding another bot

1. Add a dedicated consumer schema/provider under this plugin's server package
   and its bot account/configuration fields.
2. Add manifest settings and register shared selectors or validated matrices in
   the webapp. Leave new feature data and bot accounts empty by default.
3. Register another route/provider in the shared handler, taking one configuration
   snapshot for both its bot ID and settings. Validate its existing active bot on
   configuration load. Reuse a new per-request `botsettings.Resolver` where needed.
4. Keep errors/reporting owned by the appropriate consumer and add tests proving
   that one bot cannot retrieve another bot's settings.

Shared HTTP and membership code should not need consumer-specific changes.

## Dashboard status

`GET /admin/status` (system admins) reports the latest configuration load
(recorded with `dashboard.ConfigState` alongside `configErr`, which still makes
the settings endpoint unavailable), whether the website-publisher bot is set,
the configured channel, committee and global user/group counts, and the error
channel. The plugin has no durable work.
