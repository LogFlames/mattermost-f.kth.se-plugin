# Moderation

Provides thread locking, `/at-channel`, and size limits and review workflows for
`@channel`, `@here` and `@all`. Requires Mattermost 11.11 or later.

Install webapp dependencies, build with `make -C plugins/moderation dist`, then
upload and enable the bundle. All feature switches default to off. This plugin
owns its settings, bots, audit output and error reporting. Moderation creates a
new bot named `f.kth.se-moderation-bot` with the same display name,
`f.kth.se-plugin`. Moderation-owned bots use new usernames; existing bot
accounts are left unchanged.

## Thread locking

Thread locking is off by default. When enabled, a `:thread-locked:` reaction
on a thread's root prevents new replies, including those from administrators
and bots; existing replies can still be edited. System administrators can run
`/thread lock`, `/thread lock-but-allow-channel` or `/thread unlock` inside a
thread, or provide a post ID as an argument. The second lock allows replies
containing `@channel`, `@all` or `@here` when the author is not above the
mention deny limit.
The command operates on the root and requires access to its channel. Unlocking
removes both locking reactions from the root.
The `f.kth.se-thread-locked-bot` adds the marker reaction and sends
locked-thread notices and confirmations. An existing active bot with this
username is reused without changing its ownership, display name or profile
image; if it is absent, moderation creates it with the display name
`Thread Locked`.

When thread locking is enabled, moderation creates any missing `thread-locked`
and `thread-locked-allow-at-channel` custom emoji using the supplied
[image](assets/thread-locked-thin-128x128.png). Existing emoji are left
unchanged. Creation runs in the background and retries while the feature is
enabled; locking is unavailable until the relevant emoji exists. The moderation
bot must have permission to create custom emoji. The plugin connects to
Mattermost's local HTTP listener when available; otherwise its SiteURL must use
HTTPS (or HTTP on loopback). It uses a short-lived bot session and revokes it
after creation. Failures are reported to the error channel and server log; an
administrator can also create the emoji manually. Other plugins can provision
their own custom emoji with `internal/emoji.Ensure`.

Both reactions are reserved for the thread-locked bot. Mattermost only notifies
plugins after a reaction is saved, so other reactions are removed afterward and
can be briefly visible. If removal fails, the reaction may remain and restrict
the thread; check the error channel or server log and unlock it. If both markers
are present, the full lock takes precedence. Locking and posting are
not atomic, so concurrent operations can race. If the root's reactions cannot
be loaded, replies are allowed and the failure is reported. Disabling the
feature stops enforcement but leaves reactions in place; they take effect
again when the feature is enabled.

Other plugins can use `internal/threadlocking.Set` with a post ID and desired
state. Add their plugin IDs to the moderation allowlist first. The allowlist is
hardcoded in the server and is initially empty. The version 2 inter-plugin
endpoint rejects other callers and disabled-feature requests; each calling
plugin is responsible for authorizing its own actions. Errors can indicate a
partial or unknown outcome and should not be treated as success.

## `/at-channel` and `@channel` restrictions

These features are off by default and configured in the System Console.

`/at-channel <text>` run inside a thread posts the text, a blank line and a
permalink (`<site URL>/<team>/pl/<root post ID>`) as the user in the thread's
channel. The text can be any length and any channel member may use it. It gets
no special treatment: if the text contains `@channel`, `@here` or `@all` the
rules below apply to it as to any post.

**Size limits** apply to `@channel`, `@here` and `@all` outside code in public
and private channels. Separate require-lock and deny thresholds use Mattermost's
channel member count and apply strictly above the configured value. In role
order user, channel admin, team admin, system admin, require-lock defaults to
30, 100, 100, -1 for both channel types; deny defaults to 30, -1, -1, -1 for
public and 100, -1, -1, -1 for private channels. -1 means unlimited. Equal
thresholds are allowed; require-lock cannot exceed deny. Each team can override
individual values and higher roles inherit the most permissive lower-role
allowance. Direct and group messages are not limited.

Above deny, posts and edits are rejected. Between require-lock and deny, edits
are permitted. For an interactive reply, the post is rejected and an ephemeral
message offers **Lock thread**, **Don't lock**, or **Lock & shorten warning next
time**. Shortened warnings offer only **Lock thread** and **Don't lock**.
Locking restricts replies to those with a channel-wide mention; afterward click
**Retry**. Deny limits still apply to each user's posts and edits in a locked
thread; denied users attempting to reply receive the standard locked-thread
notice. The plugin does not retain or post the message. Lock & shorten stores a
global preference for shorter future warnings, not permission to skip the
choice. A full thread lock always takes precedence. Integrations and other
posts that cannot make this choice are rejected. The `/at-channel` suggestion
is shown only when the command is enabled and usable in that thread.

For intermediate-range root posts, automatic unfollowing is on by default and
can be overridden per team. The plugin queues durable work before accepting
the post. When the root uses `@channel`, its author receives an ephemeral
channel notice that replies will not notify everyone, while the root mention
still works normally. The worker starts processing after a short delay without
waiting for a reply. On Mattermost 11.11 an unfollow creates a non-following
membership; the first ordinary reply respects it when automatically following
root mentions. It preserves the author, reply authors, individually mentioned
users, mentioned group members, channel auto-follow preferences, users who
disabled channel mention auto-follow, and identifiable explicitly followed or
viewed threads. Before the first reply, Mattermost's thread lookup can return
404 even for an explicit follower, so an early unfollow may override their
follow.
Attribution is not always possible. Replies arriving before processing,
concurrent manual follows, and later replies that explicitly mention users or
the channel can still cause notifications or renew follows. This is best
effort, not a notification guarantee. Pending jobs are discarded when the
worker observes the feature or team setting disabled, expire after seven days
and retry failures at most five times per page. Partial or unknown outcomes
are reported.

Automatic unfollowing provisions the plugin-owned
`f.kth.se-moderation-unfollow-bot` with the **system administrator** role so it
can access private threads and change other users' follow state. Its display
name remains `Thread notification protection`. It uses short-lived in-memory
sessions, explicitly revoked after use, and never stores their tokens in plugin
state. Set Mattermost's SiteURL to HTTPS, or HTTP on loopback. The role remains
on the bot when the feature is disabled; administrators may remove it, but
enabling the feature again grants it back. If protection is unavailable or
switched off, an intermediate-range root is rejected: there is no existing
thread to lock.

Scheduled posts are checked when scheduled and again at delivery, but
Mattermost 11.11 does not expose trustworthy scheduled-delivery provenance to
the plugin. Intermediate-range scheduled replies are rejected when scheduled.
When an interactive review is available, the author can lock the thread from
the ephemeral review and then schedule the message again. Otherwise, thread
locking must be enabled and a system administrator can run
`/thread lock-but-allow-channel` in the thread. Scheduled root posts can use
automatic unfollowing when available. Edits to scheduled posts are not checked
when saved, so a user can add a channel-wide mention after scheduling; the
delivery-time check still applies and may reject the post. API clients and
scheduled posts may not display the rejection reason. Locking and posting are
not atomic. Failures are reported through the configured error channel and
server log.
