# Message statistics implementation

## Design

- The page is a webapp custom route (`/stats`) backed by two server endpoints:
  `GET /stats/channels` lists active public channels in active teams, and
  `POST /stats` returns per-user, per-day message and character counts. The
  webapp aggregates these into cumulative or per-day series and stores the
  filters in the URL query string.
- Server-wide (**All**) and team aggregates intentionally include private
  channels without exposing per-channel breakdowns. Only explicitly selected
  channels are restricted to active public channels; thread selection checks
  `read_channel` permission on the root post's channel.
- Archived channels are not filtered out of **All** and team aggregates.

## Queries

- Statistics are read directly from the Mattermost database through the
  plugin SQL store (`Posts`, `Channels`, `ChannelMembers`, `Users`). The SQL
  is PostgreSQL-specific (`to_char`, `statement_timeout`).
- Each request runs in a read-only transaction with a 15-second statement
  timeout, because the plugin SQL RPC does not propagate context cancellation.
- A process-wide lock allows one query at a time; concurrent requests get
  HTTP 429 with `Retry-After: 5`.
- Users are resolved first (limited to 201 rows to detect groups above the
  200-user limit), then posts are grouped by user and UTC day. Posts with
  `DeleteAt != 0` or a `system_` type are excluded.

## Failure handling

Validation and authorization failures are returned to the caller. Database and
channel-listing failures are reported via `internal/reporting` to the
configured error channel by `f.kth.se-statistics-bot`, with full details in
the server log.

## Dashboard status

`GET /admin/status` (system admins) reports configuration validity and whether
the error channel is set. Statistics are queried on demand, so there is no
scheduled or queued work to report.

## Code layout

- `server/stats.go`: request validation, authorization, SQL.
- `server/main.go`: configuration, bot, HTTP routing.
- `webapp/src/components/`: page, filters (URL state), and charts.
