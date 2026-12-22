# Moderation

Thread locking, the `/at-channel` command, and member-count limits for
`@channel`, `@here` and `@all`, with a review flow and automatic thread
unfollowing for large channels.

## Requirements

- Mattermost 11.11 or later, with **SiteURL** configured. Automatic unfollowing
  and emoji creation call the Mattermost REST API, which requires an HTTPS
  SiteURL (or HTTP on loopback); emoji creation uses the local HTTP listener
  instead when it is available.
- A single Mattermost server node (see [Limitations](#limitations)).

Build with `make -C plugins/moderation dist`, upload the bundle from `dist/` in
the System Console and enable the plugin. Every feature switch defaults to off.

## Features

### Thread locking

A `:thread-locked:` reaction on a thread's root post blocks new replies,
including from administrators and bots; existing replies can still be edited.
A `:thread-locked-allow-at-channel:` reaction instead allows only replies
containing `@channel`, `@here` or `@all` (still subject to the deny limits
below). If both are present, the full lock wins.

| Command | Effect |
| --- | --- |
| `/thread lock [post-id]` | Fully lock the thread. |
| `/thread lock-but-allow-channel [post-id]` | Lock except for channel-wide mention replies. |
| `/thread unlock [post-id]` | Remove both lock reactions. |

Requires system administrator (`manage_system`) permission and read access to
the thread's channel. Run it inside a thread, or pass any post ID in the
thread. Users trying to reply to a locked thread get an ephemeral notice.

Both reactions are reserved for the `f.kth.se-thread-locked-bot` bot
(*Thread Locked*); reactions added by anyone else are removed, but may be
briefly visible. Disabling the feature stops enforcement and leaves reactions
in place; they apply again when it is re-enabled.

When enabled, the plugin creates the `thread-locked` and
`thread-locked-allow-at-channel` custom emoji if missing (using
[this image](assets/thread-locked-thin-128x128.png)) and retries in the
background until it succeeds. Existing emoji are not changed. Locking is
unavailable until the emoji exists. `f.kth.se-moderation-bot` must be allowed
to create custom emoji; otherwise create the emoji manually with those names.

### `/at-channel`

`/at-channel <text>`, run inside a thread, posts the text followed by a blank
line and a permalink (`<SiteURL>/<team>/pl/<root-id>`) in the thread's channel,
as the user. Any member who can post in the channel may use it; Mattermost's
maximum message length applies. It is not exempt from the mention limits: if
the text contains `@channel`, `@here` or `@all`, the limits below apply. Only
available in team channels. Rejection messages suggest `/at-channel` where it
is usable.

### `@channel` size limits

Applies to `@channel`, `@here` and `@all` (outside code) in public and private
channels; direct and group messages are not limited. For each role there are
two member-count thresholds, applied strictly above the configured value:

- **Deny**: posts and edits containing the mention are rejected.
- **Require lock** (between require-lock and deny): edits are allowed. A reply
  is held back until the thread is locked to mention replies; a new root post
  is allowed only with automatic unfollowing.

The user is told why a post was rejected; the plugin does not retain or repost
the message. If the channel size or role cannot be checked, the post is
rejected. Posts in the configured error and audit channels are exempt.

**Review.** For a reply in the require-lock range from an interactive session,
the author gets an ephemeral message with **Lock thread**, **Don't lock** and
**Lock & shorten warning next time**. Locking adds the mention-permitting lock;
the author then clicks **Retry** to send. **Lock & shorten** saves a per-user
preference for shorter future warnings (it does not skip the choice). Reviews
expire after five minutes. Reviews need thread locking enabled; otherwise, and
for bots, integrations, OAuth apps and access tokens, such replies are
rejected. A full thread lock always takes precedence.

**Automatic unfollowing.** For a new root post in the require-lock range, the
plugin accepts the post, tells the author that replies will not notify
everyone, and about ten seconds later unfollows the thread for channel
members, so replies don't notify the whole channel while the root mention
still works. It keeps the author, reply authors, individually mentioned users,
members of mentioned groups, users whose channel or account preferences follow
threads on mentions, and users who identifiably followed or viewed the thread.
This is best effort, not a guarantee: early replies, concurrent follows and
later explicit mentions can still notify or re-follow users, and an early
unfollow can override a user's explicit follow. If automatic unfollowing is
off or unavailable, such root posts are rejected (there is no thread to lock
yet).

It uses `f.kth.se-moderation-unfollow-bot` (*Thread notification protection*),
which the plugin grants the **system administrator** role so it can act in
private channels and on other users' follow state. The role stays when the
feature is disabled; you may remove it, but enabling the feature grants it
again. Pending work is discarded when the feature or the team's unfollow
setting is turned off, and expires after seven days.

**Scheduled posts** are checked when scheduled and again at delivery. Replies
in the require-lock range cannot be scheduled until the thread is locked (via
the review, or `/thread lock-but-allow-channel` by a system administrator).
Scheduled root posts can use automatic unfollowing. Edits to scheduled posts
are only checked at delivery, which may then reject them. API clients and
scheduled posts may not show the rejection reason.

## Configuration

### General

- **Error reporting channel**, **Audit channel** and **Audit level** (**None**
  or **All supported events**: mention-rule rejections, `/at-channel` use,
  thread lock changes and completed automatic unfollows). See
  [Reporting](#reporting).

### Thread locking

- **Enable thread locking**.

### /at-channel

- **Enable /at-channel**.

### @channel size limits

- **Enable size limits**.
- **Limits**: a table of **Require lock** and **Deny** member counts per role
  (**Users**, **Channel admins**, **Team admins**, **System admins**) and
  channel type (**Public**, **Private**). `-1` is unlimited. Require-lock may
  not exceed deny; equal values mean there is no review range. A higher role
  always gets at least the most permissive allowance of the roles below it.

  Built-in defaults:

  | Role | Require lock (public and private) | Deny (public) | Deny (private) |
  | --- | --- | --- | --- |
  | Users | 30 | 30 | 100 |
  | Channel admins | 100 | -1 | -1 |
  | Team admins | 100 | -1 | -1 |
  | System admins | -1 | -1 | -1 |

  For example, with these defaults a user cannot use `@channel` in a public
  channel of more than 30 members, and must lock the thread first in a private
  channel of 31–100 members.

- **Add team** adds per-team overrides; blank values inherit the defaults.
- **Automatically unfollow on new threads**: **On (default)**, **On** or
  **Off** for the defaults, plus **Use default** per team.

Channel admins are users who can manage channel roles; team admins are users
who can manage the team.

## Reporting

The error channel receives safe reports with identifiers (users, channels,
posts) and flags outcomes that may be partial or unknown; full errors stay in
the server log. Restrict access to it. The plugin's bots post through the
server API and need no channel membership. Set Mattermost's server log level
to Debug for diagnostic messages.

## Limitations

- **Single server node.** Review decisions are serialized with an in-process
  lock, so **Lock thread** and **Don't lock** have exactly one winner only when
  Mattermost runs on one node.
- Mattermost notifies plugins only after a reaction is saved, so unauthorized
  lock reactions are removed afterwards. If removal fails, the reaction may
  remain and restrict the thread; check the error channel and unlock it.
- Locking and posting are not atomic; concurrent operations can race. If a
  root post's reactions cannot be loaded, replies are allowed and the failure
  is reported.
- Automatic unfollowing cannot prevent every notification or follow.

See [IMPLEMENTATION.md](IMPLEMENTATION.md) for design and internals.
