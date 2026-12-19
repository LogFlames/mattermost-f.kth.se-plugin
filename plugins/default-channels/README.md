# Default channels

Manages default channel membership and sidebar category placement, and
provides `/default_channel` and `/force_sync_categories`. Requires Mattermost
12.0 or later.

Install webapp dependencies, build with `make -C plugins/default-channels dist`,
then upload and enable the bundle. Configure default channels and category
placement in the System Console. The `f.kth.se-channels-bot` is granted system
administrator privileges for sidebar operations.

The Keycloak plugin requires this plugin for default-channel muting and
category placement. Team and member commands, `/mass_add` and team leave cleanup are provided by the
[General plugin](../general/README.md). Do not run it alongside the old monolith: commands and
workers overlap. Fresh installs only; configuration and queued jobs are not
migrated.

See the [default channels](../../README.md#default-channels) and
[category synchronization](../../README.md#default-channel-category-synchronization)
guides.
