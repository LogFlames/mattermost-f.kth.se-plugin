# Bot settings

Admin Console configuration for existing external bots. Initially supports the
website publisher: postable channels and languages, committee emoji/contact/name/
media mappings, and global plus committee-specific users and Mattermost groups.
It does not publish, schedule work, create bots, or store their credentials.

## Setup

1. Requires Mattermost 11.11 or later. Build with
   `make -C plugins/bot-settings dist`, upload the archive, and enable the plugin.
2. In **System Console -> Plugins -> F Bot settings**, select the existing
   website-publisher bot and fill the channel and committee matrices. All
   settings start empty; no channel, committee, or account defaults are supplied.
   WP usernames and auth tokens must be stored only by the external
   bot and are never configured or returned by this plugin.
3. Select explicit users and/or searchable Mattermost groups. Global selections
   authorize publishing for every configured committee. Group search requires
   the server's group features and appropriate administrator permissions.
4. Update the external bot to fetch
   `/plugins/se.fysiksektionen.mattermost.bot-settings/bots/website-publisher/settings`
   with its own Mattermost bearer token on every publishing request. Only the
   selected active bot can read this endpoint, not other users or administrators.

Current active group members are resolved on every fetch. Failed or archived
group lookups fail the entire fetch; the bot must not publish using partial
permissions or fall back to stale settings after a fetch failure.
An optional error channel uses the selected bot, which must be able to post there;
full diagnostics always remain in the Mattermost server log.

See [IMPLEMENTATION.md](IMPLEMENTATION.md) for the JSON contract and extension guide.
