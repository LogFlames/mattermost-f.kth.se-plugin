# Notifications

Sets notification defaults for new users and lets channel admins make channels
notification-free or muted by promoting a bot. All features are off by default.

## Requirements

- Mattermost 11.11 or later, running as a single server node.
- For notification-free and muted channels: a Mattermost **Site URL** that the
  plugin can reach over HTTPS (HTTP only on loopback).
- Build and upload the bundle as described in the
  [repository README](../../README.md#build-and-deploy).

## Features

### New user notifications

Once, when a human account (including a guest) is created, sets desktop,
desktop thread, push, and push thread notifications to all, push status to
online, and enables channel-wide and first-name mentions. Other preferences are
kept; existing users are not changed and users can change these settings later.
Channel-specific settings, such as notification-free channels, still take
precedence. Failures are reported but not retried.

### Notification-free channels

Add `@notification-free-bot` to a public or private channel and make it a
**channel admin**. Human members then get desktop and push notifications for
mentions only, with thread reply notifications set to all. When the bot loses
its channel-admin role, all four settings are reset to all for the remaining
human members.

### Muted channels

Add `@muted-channel-bot` to a channel and make it a **channel admin**. The
channel is then muted for its human members. When the bot loses its
channel-admin role while remaining a member, the channel is unmuted for all
human members, even those who muted it themselves. Removing the bot from the
channel does not unmute anyone.

### Shared behaviour

- On first enablement, current human members of eligible channels are updated;
  later, members joining an eligible channel are updated as they join.
- These settings **overwrite** the member's existing channel preference for the
  managed settings; other preferences are kept. Members may change them later.
  Bots are never modified.
- Both bots can manage the same channel. If an existing active bot already has
  the username, it is reused without changing its owner or profile.
- Changes are applied in the background, usually within a minute; while a
  feature is disabled nothing is applied, and re-enabling catches up with net
  changes.

## Configuration

**General**

- **Error reporting channel**, **Audit channel**: optional; add
  `@f.kth.se-notifications-bot` so it can post there.
- **Audit level**: **None** (default) or **Channel transitions**, which records
  when a channel becomes or stops being notification-free or muted. Individual
  member updates are not audited, and an entry does not mean that all member
  updates have completed.

**New user notifications**: **Set notification defaults for new users**.

**Notification-free channels** and **Muted channels** each have:

- **Enable notification-free channels** / **Enable muted channels**.
- **Include town-square** (default on): when off, town-square is never handled
  in any team.
- **Current notification-free channels** / **Current muted channels**: a
  read-only list, by team and category, of channels where the bot is a channel
  admin. Refresh to see changes. It remains visible while the feature is
  disabled, with a notice that the channels are not managed. Change the bot's
  membership or role to change the list.

## Important notes

- Mattermost's user-wide notification settings can still affect delivery.
- A quick leave and rejoin between checks may go unnoticed. After a restart,
  updates whose outcome was unknown may be repeated and can overwrite a change
  the member made meanwhile.
- Error posts contain identifiers only; full details are in the server log.

See [IMPLEMENTATION.md](IMPLEMENTATION.md) for internals.
