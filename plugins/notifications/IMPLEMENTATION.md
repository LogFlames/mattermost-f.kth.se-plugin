# Notifications implementation

## Bots

- `f.kth.se-notifications-bot` is owned by the plugin and posts error and
  audit reports.
- `notification-free-bot` and `muted-channel-bot` are selector bots created
  with `bot.EnsureAllowExisting`: an existing active bot with the username is
  reused unmodified. They never post; their channel-admin role marks a channel
  as eligible.

## New user notifications

`UserHasBeenCreated` runs asynchronously after account creation; no team
membership is required. It updates the user's `NotifyProps` once with
`UpdateUser`, skipping bots, and does not touch channel memberships or
channel-specific preferences.

## Channel selectors

Both channel features are instances of the shared
[`internal/channelselector`](../../internal/channelselector/) machinery; the
plugin supplies each feature's `UpdateMember` policy:

- Notification-free: `desktop`/`push` = `mention` while the bot is admin,
  otherwise `all`; `desktop_threads`/`push_threads` = `all`.
- Muted: `mark_unread` = `mention` (muted) while the bot is admin, otherwise
  `all`.

Updates merge into the member's existing `NotifyProps`, and a per
channel/user lock serializes concurrent updates. Updates are refused while the
owning feature is disabled.

### Events and reconciliation

- Mattermost membership hooks mark channels dirty in memory; a worker
  coalesces events by channel and reconciles current membership instead of
  storing one durable record per hook.
- Channels without the feature's selector bot are ineligible and are skipped
  without changing preferences or saved state, including when the bot leaves
  before a queued event is processed. Membership lookup failures still retry.
- Only the selector bot's channel-admin changes are received over an
  authenticated bot WebSocket (`channel_member_updated`), which is why a
  reachable HTTPS `SiteURL` is required.
- The worker compares every channel's saved state with its current members at
  least once a minute. This retries failed updates and recovers net membership
  and role changes missed by hooks or during WebSocket interruptions, but not
  changes that cancel out between comparisons.
- State is kept per feature in the KV store. On first enablement the plugin
  records a baseline and applies the policy to current human members of
  eligible channels; installations with a saved snapshot are not backfilled
  again.
- While a feature is disabled its work is paused and dirty marks are
  discarded; re-enabling reconciles net changes.
- The design assumes a single server node.

Muted and notification-free channels have separate state, workers, and
settings, but share the reporting and audit settings.

## Reporting

Errors go through `internal/reporting`: identifiers and HTTP status in the
channel, full diagnostics in the server log. Audit entries describe the bot's
role transition; member updates may still be pending or fail. Audit delivery
failures are reported separately to the error channel.

## Dashboard status

`GET /admin/status` (system admins) reports configuration validity, each
feature switch, and per selector the channels where it is channel admin, the
channels its bot belongs to, and member updates still pending after failures
(warning), plus channels queued in memory for the next pass. It reads the
selector index and at most 200 channel states (`channelselector.Status`).

## Code layout

- `server/main.go`: configuration, bots, hooks, HTTP routing for the console
  channel lists.
- `server/channel_policies.go`: per-feature member update policies.
- `server/new_user_notifications.go`: new-user defaults.
- `server/admin_status.go`: the admin dashboard status report.
- `internal/channelselector/`: shared state, worker, WebSocket, and console
  listing.
