# Default channels implementation

See the [administrator guide](README.md) for setup and commands.

`ChannelWillBeUpdated` runs before a rename commits, so a configured default
renamed to `town-square` only queues a `town_square_prune_` marker. The worker
rechecks the committed channel name under the `default_channels` mutex and
then removes the ID from the saved configuration; markers for renames that did
not commit are discarded. Renames while default channels are disabled are not
pruned.

The join/leave setting is tracked per team and was applied to the Town Square
of that time. When a channel in a selected team is renamed to `town-square`,
`ChannelWillBeUpdated` returns a copy with `DisableJoinLeaveMessages` set, so
the setting commits atomically with the rename, whichever plugin or API made
it. The former Town Square keeps its setting. Renames while default channels are disabled are not handled.

Membership hooks coalesce category intents in memory before flushing them
into durable jobs; a restart before the flush can lose those intents. The
worker processes the saved jobs, checks that their features are still enabled,
and creates a temporary REST session only when category cleanup needs it.
Category jobs checkpoint member progress in pages of at most 100. Each page is
persisted before sidebar mutation; successful members are removed from the
pending set and saved together after the page. A crash replays the page, so
per-member mutations must remain idempotent. Cleanup category IDs are saved
before the corresponding sidebar move.
To protect the session token, the REST client requires an HTTPS SiteURL
except on loopback and does not follow redirects.
`server/sidebar` contains placement rules used by the preview and worker;
the plugin owns permissions, job progress, API updates, and cleanup.

Failed category jobs retry with exponential backoff capped at 256 seconds.
After 20 failed attempts (about 55 minutes) a job is dropped and reported to
the error channel with its channel and team IDs, unprocessed member count,
and any partially applied changes; admins can re-run it from the admin
dashboard. A dropped child of `/force_sync_categories` is kept as done so the
parent can still finish; a dropped parent deletes its children. New member
intents merged into an existing job reset its retry budget and keep
previously recorded cleanup category IDs.

The dashboard's `default_backfill` action previews missing active team members
with `dashboard.AddMissingMembers` across the team's configured default
channels and queues one `default_channel_add_` job per channel with
`Scanned` set and the reviewed users pending, so the existing worker rechecks
settings, team membership and user state. The status page counts queued
`default_channel_add_`, `town_square_prune_` and `category_sync_` keys and
pending join/leave setting updates.
