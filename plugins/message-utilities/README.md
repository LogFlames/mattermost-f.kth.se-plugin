# Message utilities

Provides text-emoticon preservation, join/leave message filtering, moderator
reminders, `@reactions` expansion, `/at-channel` and `@channel` restrictions. Requires Mattermost 11.11 or later.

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

## `/at-channel` and `@channel` restrictions

Three independent features, each off by default and configured in its own
System Console section.

`/at-channel <text>` run inside a thread posts the text, a blank line and a
permalink (`<site URL>/<team>/pl/<root post ID>`) as the user in the thread's
channel. The text can be any length and any channel member may use it. It gets
no special treatment: if the text contains `@channel`, `@here` or `@all` the
rules below apply to it as to any post.

**Size limits** reject `@channel`, `@here` and `@all` (outside code) in public
or private channels larger than the author's limit. There are four roles
(user, channel admin, team admin, system admin) and separate limits for public
and private channels, defaulting to 30, 100, 100 and -1 (unrestricted) members
for both. Each team can override any individual value; blank means inherit.
A role may always use the limit of a lower role. Direct and group messages are
not limited. The size is Mattermost's channel member count.

**Channel overrides** replace size limits for selected channels. Each team can
have multiple selections with different actions and exempt roles. An exempt
role and above is allowed regardless of the size limit. Each channel may be
explicitly selected only once. The first selection for a team may also include
the default channels from the team/channels plugin (message-utilities may read
the default channels; placements remain identity-only). An explicit channel
selection takes precedence over that default-channel selection. If defaults
cannot be read, mentions without an explicit selection are rejected in teams
that include defaults and the failure is reported. Unselected channels use
size limits normally.

Each configuration picks its own action: the size-limit defaults, each
size-limit team override (blank inherits the default) and each channel
selection. Channel selections can also allow mentions without size limits.
The other actions are reject; reject and suggest `/at-channel`; or allow and
lock the thread (rejects instead when thread locking is not enabled). The
`/at-channel` suggestion is shown only for thread replies; root posts receive a
plain rejection. The System Console tables start with just the defaults; add a
team to list it and configure how it deviates. Listed teams are highlighted.
Removing a channel selection returns its channels to the applicable default
selection or size limits.
Posts by bot accounts and system messages are never restricted, and edits are
checked like new posts, so an edit adding a mention can be rejected.

Rejections show a reason and also send the author an ephemeral explanation
that never quotes the message; mention rule actions are audited with IDs only.
Mattermost evaluates scheduled posts when they are sent, so a restricted
scheduled post, or one affected by a later settings change, can fail without
the author seeing the reason at scheduling time. API clients, integrations and
imports may likewise ignore the rejection reason. Locking after a post is not
atomic; failures are reported to the error channel.

Externally owned bots are not modified; ask their owner to reactivate them if
necessary. The `f.kth.se-messages-bot` must be owned by this plugin. Do not run
these features simultaneously in the old monolithic plugin.
