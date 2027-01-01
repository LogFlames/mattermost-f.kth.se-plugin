# General

Small community features: default-team onboarding, reaction channel joins,
team and member commands, `/mass_add`, moderator reminders, `@reactions`
mentions, text-emoticon preservation, and client fixes. Every feature is off
by default and enabled separately.

## Requirements

Mattermost 11.11 or later. Build and upload the bundle as described in the
[repository README](../../README.md#build-and-deploy).

## Features

### Onboarding

Adds newly created, non-bot users whose Mattermost authentication method is
selected to the **Default teams**, in order. Supported methods: email/password,
LDAP, SAML, OpenID Connect, GitLab, Google, and Office 365. Selection matches
the method stored in Mattermost, not an upstream provider behind OpenID or
SAML. Existing users are not backfilled. Failures are reported and not
retried; memberships already added are kept, so add missing teams manually.
Keycloak's international-student onboarding runs independently if also
enabled.

### Reaction channel joins

Each rule names a post ID, one or more emoji (`:name:`), and destination
channels. Reacting to that post with a listed emoji adds the user to those
channels. Repeat a post ID to map different emoji to different channels.

> **Warning:** anyone who can react to the post gains access to the
> destinations, including private channels. Choose posts and channels
> carefully.

Only new reactions are processed; removing a reaction does not remove
membership. Mattermost's channel membership restrictions still apply.
The [Admin dashboard](../admin-dashboard/README.md)'s **Add earlier
reactors** action previews and adds users who reacted before an entry was
configured, for one entry or all entries. Bots and deactivated users are
skipped; users outside the channel's team are listed but not added.

### Team and member commands

- `/team list`: teams you belong to and public teams you can join.
- `/team join <team>`: join a team that allows open invites.
- `/team leave <team>`: leave a team.
- `/member add|remove @<username> [team]`: add or remove another user. Without
  `[team]`, it uses the team of the current channel. Requires Mattermost's
  permission to add or remove team members in that team.

Team names are URL names (as shown by `/team list`). Results are only visible
to you.

### Mass add

`/mass_add` adds every active member of the current team to the current
channel, without removing anyone. It requires permission to manage members of
that channel and reports the number of additions, failures, and skipped users.
The same setting enables the Admin dashboard's **Add team members** action.

### Admin dashboard actions

These system-admin actions are only available from the
[Admin dashboard](../admin-dashboard/README.md), each behind its own setting:

- **Search posts** finds the 100 newest posts matching a regular expression
  (Go RE2 syntax; prefix `(?i)` to ignore case) in selected channels, or in
  all public channels of selected teams. Channel membership is not checked;
  each search is recorded in the audit channel.
- **Switch Town Square** gives the current Town Square a new URL name, makes
  another public channel the team's Town Square, and adds current non-guest
  team members to it. Old channel links stop working; nobody is removed.
- **Change team URL** changes a team's URL name. Old team links stop working.

The dashboard's status page shows whether the settings are valid, each
feature switch, the reporting channels and the number of reaction channel
entries.

### Team leave cleanup

After a server-initiated team leave (for example `/team leave` or removal by
someone else), Mattermost 11.11's web and desktop apps keep stale channel data
for that team, which breaks rejoining without a reload
([mattermost/mattermost#40273](https://github.com/mattermost/mattermost/issues/40273)).
**Enable team leave cleanup** applies Mattermost's per-channel client cleanup
and clears the remaining stale post lists. It only works in clients where the
plugin's webapp is loaded and makes no additional channel-leave API requests.

### Moderator reminders

In **Channels to moderate**, a top-level message from a human that does not
start with a Markdown heading (`#` to `#####`) gets an ephemeral reminder,
visible only to its author, asking them to add a `### Title`. No bot needs to
be in the channel. The reminder text refers to ~evenemang and ~general.

### `@reactions` mentions

A thread reply starting with `@reactions` has it replaced, when posted or
edited, with a mention of every user who reacted to the thread's root post.
The `@reactions` bot account makes the name appear in mention autocomplete;
an existing active bot with that username is reused.

### Text emoticons

**Prevent text-to-emoji conversion** inserts a zero-width space into text
emoticons such as `:)`, `;)`, `:D`, `:P`, and `<3` when they stand alone
between spaces, so Mattermost does not render them as emoji.

### Interface fixes

Two independent CSS compatibility fixes for the web and desktop apps (not
native mobile apps):

- **Wrap profile popover text** lets non-heading profile popover text wrap.
- **Adjust System Console layout** removes the System Console's targeted
  overflow and wrapper-height rules.

They depend on Mattermost's internal CSS; check profile popovers and System
Console scrolling after enabling them and after Mattermost upgrades. Clients
update when the setting changes or they reconnect. If Mattermost's generated
CSS was edited directly, restore the original assets first.

## Configuration

System Console sections and their switches:

| Section | Settings |
|---|---|
| **General** | **Error reporting channel**, **Audit channel**, **Audit level** (**None** or **All supported events**) |
| **Team membership** | **Enable team and member commands**, **Enable team leave cleanup** |
| **Channel membership** | **Enable mass add** |
| **Admin dashboard actions** | **Enable regex post search**, **Enable Town Square switch**, **Enable team URL rename** |
| **Onboarding** | **Enable onboarding**, **Authentication methods** (none by default), **Default teams** |
| **Interface fixes** | **Wrap profile popover text**, **Adjust System Console layout** |
| **Text emoticons** | **Prevent text-to-emoji conversion** |
| **Moderator reminders** | **Enable moderator reminders**, **Channels to moderate** |
| **Reactions mentions** | **Enable reactions mentions** |
| **Reaction channel joins** | **Enable reaction channel joins**, **Reaction channel rules** |

Invalid reaction channel rules (missing post ID, emoji, or channel) prevent
saving while the feature is enabled.

## Reporting

Add `@f.kth.se-general-bot` to the error and audit channels. Error posts
include identifiers such as the rule entry number and HTTP status; full errors
are in the server log, and `/mass_add` and `@reactions` diagnostics appear at
the Mattermost **Debug** log level. With **All supported events**, the audit
channel records moderator reminders, reaction channel joins, `/team` and
`/member` changes, mass adds, and admin dashboard actions.

Thread locking and channel-wide mention limits are in the
[Moderation plugin](../moderation/README.md). See
[IMPLEMENTATION.md](IMPLEMENTATION.md) for internals.
