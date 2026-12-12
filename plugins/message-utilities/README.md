# Message utilities

Provides text-emoticon preservation, join/leave message filtering, moderator
reminders and `@reactions` expansion. Requires Mattermost 11.11 or later.

Install webapp dependencies, build with `make -C plugins/message-utilities dist`,
then upload and enable the bundle. Configure each feature in the System Console.
Moderator reminders use this plugin's `f.kth.se-messages-bot`; invite it where
needed. `@reactions` is represented by the `reactions` bot. The plugin reuses
an existing active bot with that username, including one owned by a user or
another plugin; otherwise it creates its own.

## Join/leave messages

On Mattermost 12, channel managers can turn off **Join/Leave System Messages**
under **Channel Settings > Configuration**. This requires permission to manage
the channel's properties, not necessarily system-admin access. Mattermost hides
existing and new membership messages, including guest and team events, rather
than deleting them. Hidden messages reappear if the setting is turned back on;
notifications for users added to a channel or team can still be delivered.

To transition existing bot-selected channels, configure each channel in
Mattermost before disabling the legacy filter in the System Console. The plugin
does not change channel settings or bot memberships automatically. If native
filtering is already enabled, the legacy historical cleanup cannot see hidden
membership messages.

The bot-based join/leave filter remains available as legacy Mattermost 11
support and is off by default. It uses the configured bot's channel memberships;
select an existing bot and invite it to the desired channels. Error and audit
reporting channels are excluded from the plugin's message filters.

The external bot process is not required for membership selection; retain its
account and channel memberships if stopping it. On Mattermost 11, rejecting a
join/leave post can cause a membership operation to report an error after the
membership changed, and asynchronous membership hooks can leave the filter
briefly out of date. Optional settings, disabled by default, delete historical
join, leave, add and remove posts or promote the selected bot to channel admin
when it joins a channel. These actions run only on new joins while filtering is
enabled, not for existing memberships when settings are enabled or on startup.
Promotion uses Mattermost's channel-member role API and may fail for custom
channel or team schemes; failures are reported. Cleanup can be partial if an
operation fails or the feature is disabled while it runs.

## Reaction channel joins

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

Thread locking, `/at-channel` and `@channel` limits are managed by the
[Moderation plugin](../moderation/README.md).
