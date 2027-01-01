# Default channels

Automatically adds team members to configured channels and synchronizes their
sidebar placement with channel default categories. Requires Mattermost 12.0+.
See the [build and installation instructions](../../README.md#build-and-deploy).
Both features are off by default.

## Default channels

In **System Console → Default channels**, enable **Enable default channels**.
Choose channels under **Default channel configuration** and press **Save**:
newly selected defaults queue an addition of existing team members, including
guests; new team members are added automatically. Adding and removing entries
only changes a draft until saved. If queueing fails after saving, save again
to retry. Existing defaults are not backfilled at startup.

Team administrators can also run these commands in a channel:

- `/default_channel set` makes it a default and queues existing members.
- `/default_channel unset` stops future additions without removing members.
- `/default_channel list` lists the team's defaults and their categories;
  Town Square is shown separately as a built-in channel.

Town Square is always a default channel and cannot be set. If a configured
default channel is renamed to `town-square` (for example by the General
plugin's **Switch Town Square** action), it is removed from the configured
list within a few seconds.

Members can leave after being added; membership is not continuously enforced.
Archived channels, deactivated users, and users who have left the team are
skipped. Work runs in the background and pauses while disabled. Avoid
simultaneous console edits and commands: configuration updates can conflict.

Optionally select teams under **Hide join and leave messages in default
channels**. Mattermost's native setting hides those messages, including in
Town Square. If another channel later becomes the team's Town Square, its
messages are hidden too. Removing a selection does not restore the former
setting or delete messages.

## Category synchronization

Enable **Category synchronization → Enable category synchronization** to
apply changes to a channel's default category to its members' sidebars. This
can override Favorites or personal placement and remove affected empty custom
categories; unrelated and built-in categories are retained. Clearing a default
places the channel under Channels. Archived channels are retained and fall
back to Channels if restored.

Optionally enable **Enable category placement on team join** to place a new
team member's joined channels, including Town Square and Off-Topic. This
requires category synchronization, but not the default-channel feature.
Work queued by this option pauses while it is disabled.

Team administrators can run `/force_sync_categories` in a team to apply
existing defaults to members of its active public and private channels and
clean up applicable empty categories. The
[Admin dashboard](../admin-dashboard/README.md) also offers preview and
synchronization actions, an action that queues every active team member
missing from the team's default channels (this re-adds members who left), and
a status page with the settings, feature switches and queued work. Completion counts can undercount changes after a
crash; a partial result means some jobs were dropped and should be re-run.
Category jobs retry failures up to 20 attempts, then report the incomplete
work. After failed channel-leave cleanup, affected users may need to remove
empty categories manually. Concurrent manual sidebar edits can conflict with
synchronization.

Sidebar operations use `f.kth.se-channels-bot`, which is granted the system
administrator role. Category cleanup requires a reachable HTTPS SiteURL
(HTTP is allowed on loopback). A restart immediately after a membership event
can lose its not-yet-queued category placement; re-run synchronization if
needed.

## Reporting and related plugins

Configure **Error reporting channel**, **Audit channel**, and **Audit level**
under **General** to receive operational failures and optional action audits.
See the [Keycloak plugin](../keycloak/README.md) for international onboarding
and the [General plugin](../general/README.md) for team and member commands.

[Implementation and operation](IMPLEMENTATION.md)
