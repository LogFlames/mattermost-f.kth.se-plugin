# Message utilities

Provides text-emoticon preservation, join/leave message filtering, moderator
reminders and `@reactions` expansion. Requires Mattermost 11.11 or later.

Install webapp dependencies, build with `make -C plugins/message-utilities dist`,
then upload and enable the bundle. Configure each feature in the System Console.
Join/leave filtering uses the configured bot's channel memberships; select an
existing bot and invite it to the desired channels. Moderator reminders and
optional debug messages use this plugin's `f-message-utilities` bot; invite it
where needed. `@reactions` is represented by the plugin-owned `reactions` bot.

Fresh installs are supported; existing bots owned by another plugin are not
adopted. Do not run these features simultaneously in the old monolithic plugin.
