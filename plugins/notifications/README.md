# Notifications

The notifications plugin contains new-user notification defaults,
notification-free channels and muted channels. It
requires Mattermost 11.11 or later. Install webapp dependencies, build with `make -C plugins/notifications dist`,
upload the bundle, and enable the plugin in Mattermost.

The plugin creates `@f.kth.se-notifications-bot` for operational error and
audit reports. Add it to the configured reporting channels so it can post
there. The separate `@notification-free-bot` identifies channels and receives
channel events; it does not post reports. `@muted-channel-bot` independently
identifies channels whose human members should have the channel muted.

## New user notifications

This feature is off by default. When enabled, it sets notification defaults
once for newly created human users (including guests): desktop, desktop threads,
push and push threads to `all`, push status to `online`, and channel mentions
and first-name mentions to enabled. Other user notification preferences are
preserved. Existing users are not changed, and users can subsequently change
their settings.

The user-created hook runs asynchronously after account creation; a team
membership is not required. The feature does not join or leave channels or
modify channel-specific preferences. Channel-specific settings, including
notification-free channels, can override the user-wide defaults. Failures are
reported to the server log and configured error channel; they are not retried.

## Notification-free channels

The shared selector machinery lives in
[`internal/channelselector`](../../internal/channelselector/); feature policies
are owned by the notifications plugin.

The feature is off by default. Enable it in the System Console, then add
`@notification-free-bot` to each desired channel and make it a channel admin.
An existing active bot with that username is reused without changing its owner
or profile; otherwise the plugin creates it. To receive operational reports,
configure an error channel and ensure that `@f.kth.se-notifications-bot` can post there.

Optionally configure an audit channel and set the audit level to **Channel
transitions**. The plugin records when channels become or stop being
notification-free, not individual member changes. Each entry describes the
bot's role transition; member notification updates may still be pending or
fail. The reporting bot must be able to post to the audit channel; audit
delivery failures are reported separately.

For human members joining an eligible channel, or when the bot becomes a
channel admin, desktop and push channel notifications are set to `mention`
and both channel thread notification settings to `all`. When the bot loses
channel-admin status, all four settings are set to `all` for the other human
members. These settings overwrite existing channel preferences. Other
notification properties and user-wide preferences are not changed.
Mattermost's user-wide settings can still affect delivery.

The town-square option defaults to on. When off, notification-free handling
skips town-square in every team.

The System Console shows the bot's current eligible channels by team and
channel category. Refresh to pick up role or membership changes. This list
uses the saved town-square setting; it remains visible when handling is
disabled, with a notice that the channels are not currently being managed.
The list is read-only: change the bot's membership or channel-admin role to
change which channels are eligible.

On first enablement, the plugin applies the settings to current human members
of eligible channels. Existing installations with a saved snapshot retain
their state and are not backfilled again. Channel joins and leaves are reported by Mattermost's channel
membership hooks and durably queued; a worker processes them in batches,
reading each channel's state once and saving it once per bounded chunk of
members rather than once per member. Only the notification-free bot's
channel-admin changes arrive over an authenticated bot WebSocket. The worker
also compares every channel's saved state with its current members at least
once a minute, which retries failed updates and recovers net membership and
role changes missed by hooks or during WebSocket interruptions. The plugin
assumes a single server node. A membership change
whose hook could not be queued, including a rapid leave and rejoin, cannot be
recovered unless the net membership differs. Updates whose outcome is unknown
after a restart may be repeated, which can overwrite a preference the member
changed in the meantime. Work is paused while the feature is disabled and queued events are
discarded; re-enabling reconciles net changes. The
configured Mattermost SiteURL must be
reachable by the plugin over HTTPS (HTTP is permitted only on loopback).

## Muted channels

This feature is off by default and has its own enable switch, town-square
option and read-only eligible-channel list. Add `@muted-channel-bot` to each
desired channel and make it a channel admin. An existing active bot with that
username is reused without changing its owner or profile.

On first enablement, when the bot becomes a channel admin, and when a human
member joins an eligible channel, the plugin mutes that channel for those
members. When the bot loses channel-admin status while remaining a member,
it unmutes the channel for its human members, even if they had muted it
themselves. Removing the bot from the channel does not unmute members.
These operations overwrite the channel mute setting but preserve other
notification properties. Members may subsequently change their settings.
Bots are not modified.

The muted and notification-free features have separate state, workers and
settings; both bots can manage the same channel. They share the reporting and
audit channel settings, and audits describe channel transitions rather than
individual member updates. The baseline, batching, retries, disabled behavior,
single-node assumption and SiteURL requirements described above apply to
muted channels too.
