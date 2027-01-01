# Moderation implementation

Administrator-facing behavior and configuration are in the
[README](README.md). This file records design decisions and internals.

## Code layout

- `server/main.go`: configuration, bot setup, command registration and the
  post hooks (`MessageWillBePosted`, `MessageWillBeUpdated`,
  `ScheduledPostWillBeCreated`).
- `server/thread.go`, `server/thread_emoji.go`, `server/thread_http.go`:
  reaction-based locks, `/thread`, emoji provisioning and the inter-plugin
  endpoint.
- `server/at_channel.go`: `/at-channel`.
- `server/mentions.go`: limit resolution and the mention decision.
- `server/mention_review.go`: the ephemeral review and its action endpoint
  (`/mentions/review`).
- `server/mention_unfollow.go`: the durable automatic-unfollow worker.
- `server/admin_status.go`: the admin dashboard status report.
- `webapp/src/components`: the **Limits** System Console control.

## Bots

`f.kth.se-moderation-bot` (*f.kth.se-plugin*) reports errors and audits, sends
mention notices and creates emoji. `f.kth.se-thread-locked-bot` is created only
when thread locking is enabled; an existing active bot with that username is
reused without changing its owner, display name or profile image (the plugin
sets the image only on a bot it owns).
`f.kth.se-moderation-unfollow-bot` is created and granted the system
administrator role only when size limits and some team's automatic unfollowing
are enabled.

## Thread locks

Lock state is the presence of the marker reactions on the root post, so it
survives restarts and needs no plugin state. Reactions are only reported to
plugins after they are saved, so reserved reactions from other users are
removed in the reaction hook rather than prevented. Reply enforcement reads the
root's reactions in `MessageWillBePosted`; when they cannot be loaded, the
reply is allowed and reported (fail open), unlike mention limits, which fail
closed.

Emoji provisioning runs in a background worker while thread locking is
enabled. It creates a short-lived session for the moderation bot, connects to
the loopback listener when the server listens without TLS (otherwise to an
HTTPS, or loopback HTTP, SiteURL), uploads the emoji and revokes the session.
`internal/emoji.Ensure` is shared so other plugins can provision their own
emoji.

Other plugins can change locks with `internal/threadlocking.Set(api, postID,
locked)`, which calls `/internal/v2/thread-locking` through the inter-plugin
API. Moderation accepts only plugin IDs in the hardcoded
`threadPluginAllowlist` (initially empty) and rejects requests while thread
locking is disabled. Callers authorize their own users; errors may mean a
partial or unknown outcome and must not be treated as success.

## Mention limits

Thresholds resolve per value: built-in default, then the configured default,
then the team override. A role's effective threshold is the most permissive of
its own and all lower roles'. The user's level is the highest of system admin
(`manage_system`), team admin (`manage_team`) and channel admin
(`manage_channel_roles`). Channel size is Mattermost's channel member count.
Mentions inside code are ignored (`internal/mentions`).

When the channel or its statistics cannot be loaded, the post is rejected
(fail closed). The unfollow marker property is stripped from incoming posts and
preserved across edits, so users cannot forge or remove it.

## Review flow

A review is stored under `mention_review_<id>` with a five-minute KV expiry and
bound to the user, channel, root and team. Only interactive user sessions get a
review; OAuth, personal access token and bot sessions cannot answer it. The
action handler re-checks that size limits and thread locking are enabled, the
user can still post, the emoji exists, and the policy still requires a lock
before adding the mention-permitting reaction.

Review actions are serialized per review with a striped in-process mutex held
from loading the review through locking the thread and consuming the review
with compare-and-delete, so **Lock thread** and **Don't lock** have exactly one
winner. This assumes a single server node. A failed lock leaves the review
available for retry, and every lock that changes the thread is audited. The
shorter-warning preference is stored under `mention_short_<user-id>`.

Scheduled posts are checked in `ScheduledPostWillBeCreated` and again in
`MessageWillBePosted` at delivery, because Mattermost 11.11 does not expose
trustworthy scheduled-delivery provenance. Edits to scheduled posts have no
hook and are only caught at delivery.

## Automatic unfollowing

Before a require-lock root post is accepted, a job is stored under
`mention_unfollow_<id>` and the post is tagged with the job ID
(`fysik_mention_unfollow`). The worker starts about ten seconds later without
waiting for a reply. It finds the post by the tag (bounded channel scan), then
pages through channel members and unfollows those not preserved, recording
handled users after each change so a retry does not repeat them. Jobs whose
post was never found expire after five minutes; others after seven days, which
is reported. Each page retries failures at most five times with increasing
delay. Jobs are discarded when the worker sees the feature or the team setting
disabled. Partial or unknown outcomes are reported.

On Mattermost 11.11 an unfollow creates a non-following thread membership, and
the first ordinary reply respects it when auto-following root mentions. Before
the first reply, Mattermost's thread lookup can return 404 even for an explicit
follower, so an early unfollow may override that follow. Replies arriving
before processing, concurrent manual follows and later explicit mentions can
still notify or re-follow users.

The worker uses the unfollow bot through the REST API with a short-lived
in-memory session that is revoked after use; tokens are never stored in plugin
state. The REST client requires an HTTPS SiteURL, or HTTP on loopback.

## Dashboard status

`server/admin_status.go` serves `GET /admin/status` (system admins):
configuration validity, the feature switches (including whether automatic
unfollow is active), whether the thread-locked and unfollow bots are set up
while needed, the queued unfollow job count (warning when jobs are retrying;
at most 100 jobs are decoded), and the reporting channels. Mention reviews
expire after five minutes and are not counted.
