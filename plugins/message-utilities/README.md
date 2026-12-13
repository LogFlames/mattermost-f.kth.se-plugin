# Message utilities

Provides text-emoticon preservation, moderator reminders and `@reactions`
expansion. Requires Mattermost 11.11 or later.

Install webapp dependencies, build with `make -C plugins/message-utilities dist`,
then upload and enable the bundle. Configure each feature in the System Console.
Moderator reminders use this plugin's `f.kth.se-messages-bot`; invite it
where needed. `@reactions` is
represented by the `reactions` bot. The plugin reuses an existing active bot
with that username, including one owned by a user or another plugin; otherwise
it creates its own.

Reaction channel joins are disabled by default. Enable them and add a rule for
each post ID, selecting one or more emoji names in `:name:` format and
destination channels. Repeat the post ID to map different
reactions to different channels.
Anyone able to react to that post can gain access to the selected channels,
including private channels, so choose the post and destinations carefully.
Only new reactions are processed; removing a reaction does not remove channel
membership. Channel joins are subject to Mattermost's membership constraints.
Failures are reported through the configured error channel and server log;
successful joins can be recorded in the audit channel.

The two **Interface fixes** are independently disabled by default. Profile
popover wrapping removes the non-heading `white-space: nowrap` declaration.
The System Console layout fix removes the targeted console overflow and wrapper
height declarations, while retaining other applicable CSS rules. These
compatibility fixes run in the web and desktop webapps, not native mobile
apps. They depend on Mattermost's internal CSS selectors; verify profile text,
System Console layout and scrolling after enabling them and after upgrades.
Clients update when settings change or their connection is restored. Disable
the corresponding setting to restore the original declarations.
If the generated Mattermost CSS was previously edited directly, restore the
original assets before using these switches; the plugin cannot restore a
declaration already missing from the served stylesheet.

Thread locking, `/at-channel` and `@channel` limits are managed by the
[Moderation plugin](../moderation/README.md).
