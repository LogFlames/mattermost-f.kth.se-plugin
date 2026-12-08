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

## Thread locking

Thread locking is off by default. When enabled, a `:thread-locked:` reaction
on a thread's root prevents new replies, including those from administrators
and bots; existing replies can still be edited. System administrators can run
`/thread lock` or `/thread unlock` inside a thread, or provide a post ID as
an argument. The command operates on the root and requires access to its
channel. Unlocking removes all matching reactions from the root.
The plugin-owned `f.kth.se-thread-locked-bot` adds the marker reaction and
sends locked-reply notices, using the supplied image as its profile picture.

Before enabling thread locking, upload the supplied
[image](assets/thread-locked-thin-128x128.png) as a custom emoji named
`thread-locked` in Mattermost. An administrator or other user with permission
to create custom emoji must perform this step. The plugin
checks that the emoji exists and reports a failure if it cannot be verified; it
does not create the emoji or require the bot to have emoji-creation permission.

The reaction is reserved for the thread-locked bot. Mattermost only notifies plugins
after a reaction is saved, so other reactions are removed afterward and can be
briefly visible. If removal fails, the reaction may remain and block the thread;
check the error channel or server log and unlock it. Locking and posting are
not atomic, so concurrent operations can race. If the root's reactions cannot
be loaded, replies are allowed and the failure is reported. Disabling the
feature stops enforcement but leaves reactions in place; they take effect again
when the feature is enabled.

Other plugins can use `internal/threadlocking.Set` with a post ID and desired
state. Add their plugin IDs to the message-utilities allowlist first. The
allowlist is hardcoded in the server and is initially empty. The version 2
inter-plugin endpoint rejects other callers and disabled-feature
requests; each calling plugin is responsible for authorizing its own actions.
Errors can indicate a partial or unknown outcome and should not be treated as
success.

Externally owned bots are not modified; ask their owner to reactivate them if
necessary. The `f.kth.se-messages-bot` must be owned by this plugin. Do not run
these features simultaneously in the old monolithic plugin.
