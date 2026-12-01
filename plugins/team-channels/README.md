# Teams and channels

Manages default channel membership and sidebar category placement, and
provides `/default_channel`, `/force_sync_categories`, `/mass_add`, `/team`
and `/member`. Requires Mattermost 11.11 or later.

Install webapp dependencies, build with `make -C plugins/team-channels dist`,
then upload and enable the bundle. Configure default channels and category
placement in the System Console. The `f.kth.se-channels-bot` is granted system
administrator privileges for sidebar operations; configure the optional debug
channel to accept its posts.

The identity plugin requires this plugin for default-channel muting and
category placement. Do not run it alongside the old monolith: commands and
workers overlap. Fresh installs only; configuration and queued jobs are not
migrated.

See the [default channels](../../README.md#default-channels) and
[category synchronization](../../README.md#default-channel-category-synchronization)
guides.
