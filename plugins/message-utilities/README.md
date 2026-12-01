# Message utilities

Provides text-emoticon preservation, join/leave message filtering, moderator
reminders and `@reactions` expansion. Requires Mattermost 11.11 or later.

Install webapp dependencies, build with `make -C plugins/message-utilities dist`,
then upload and enable the bundle. Configure each feature in the System Console.
Join/leave filtering uses the configured bot's channel memberships; select an
existing bot and invite it to the desired channels. Moderator reminders use
this plugin's `f.kth.se-messages-bot`; invite it
where needed. `@reactions` is represented by the `reactions` bot. The plugin
reuses an existing active bot with that username, including one owned by a user
or another plugin; otherwise it creates its own.

Externally owned bots are not modified; ask their owner to reactivate them if
necessary. The `f.kth.se-messages-bot` must be owned by this plugin. Do not run
these features simultaneously in the old monolithic plugin.
