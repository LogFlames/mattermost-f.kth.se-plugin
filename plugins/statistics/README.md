# Message statistics

A page where signed-in users compare message counts, character totals, and
characters per message across users, teams, channels, and threads.

## Requirements

Mattermost 11.11 or later. No external services. Build and upload the bundle as
described in the [repository README](../../README.md#build-and-deploy).

## Features

Open `/plug/se.fysiksektionen.mattermost.statistics/stats` (the System Console
shows a **Statistics page** link). Any signed-in user can use it.

- **Filter**: **All**, **Specific team**, or **Specific channel**. With
  **All**, **Include DMs** adds the selected users' direct and group messages.
- **Users**: **Choose users** individually, **Channel members** of a public
  channel, or **Thread members** (authors in a thread, given its root message ID
  or permalink).
- **Time range**: **All time** (default), the last 7/30/90 days, the last year,
  or **Custom dates** of up to 366 days.
- Press **Show** to load results. Charts show a **Cumulative total** (default)
  or **Per day** values. The URL keeps the filters, so it can be shared.

## Configuration

| Setting | Purpose |
|---|---|
| **Error reporting channel** | Optional channel for operational errors. Add `@f.kth.se-statistics-bot` so it can post there. |

Full error details stay in the Mattermost server log.

## Important notes

- Reports contain aggregates only, never message text. However, **All** and
  team totals include private and archived channels, and **Include DMs**
  includes direct and group messages, for every selected user. Any signed-in
  user can view these totals.
- **Specific channel** and **Channel members** accept only active public
  channels; **Thread members** requires read access to the thread.
- Days are counted in UTC. Deleted and system posts are excluded.
- At most 200 users per query. Only one report is computed at a time; others
  are asked to retry after a few seconds.

See [IMPLEMENTATION.md](IMPLEMENTATION.md) for internals.
