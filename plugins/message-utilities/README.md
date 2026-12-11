# Message utilities

Provides text-emoticon preservation, join/leave message filtering, moderator
reminders and `@reactions` expansion. Requires Mattermost 11.11 or later.

Install webapp dependencies, build with `make -C plugins/message-utilities dist`,
then upload and enable the bundle. Configure each feature in the System Console.
Join/leave filtering uses the configured bot's channel memberships; select an
existing bot and invite it to the desired channels. Moderator reminders use
this plugin's `f.kth.se-messages-bot`; invite it where needed. `@reactions` is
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

Thread locking, `/at-channel` and `@channel` limits are managed by the
[Moderation plugin](../moderation/README.md).
