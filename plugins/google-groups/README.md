# Google Groups

Use Google Workspace groups from Mattermost: add group members to channels and
teams once or on a schedule, keep Mattermost usergroups in sync with Google
Groups, and manage Google Group membership with `/google group` (alias
`/ggroup`).

## Requirements

- Mattermost 11.11 or later. Build and upload the bundle as described in the
  [repository README](../../README.md#build-and-deploy).
- A Google Cloud service account with **domain-wide delegation** for these
  scopes, and the **Cloud Identity API** enabled in its project:
  - `https://www.googleapis.com/auth/admin.directory.group.readonly`
  - `https://www.googleapis.com/auth/admin.directory.user.readonly`
  - `https://www.googleapis.com/auth/cloud-identity.groups.readonly`
  - `https://www.googleapis.com/auth/cloud-identity.groups`
- Mattermost users are matched to Google accounts by email address.
- Do not run it alongside the old monolithic plugin; commands and scheduled
  jobs overlap. Configuration and sync state are not migrated.

## Features

`/ggroup ...` is equivalent to `/google group ...`. Group arguments may omit the
domain: `team` means `team@<Organization domain>`. **Group aliases** take
precedence over real groups. Every change opens a confirmation dialog showing
the group, its member count, and the first five members; confirmations expire
after five minutes and the group is re-read before applying.

### One-off channel and team changes

| Command | Effect |
|---|---|
| `/google group add <group>` | Add the group's users to the current channel. |
| `/google group remove <group>` | Remove the group's users from the current channel (never you). |
| `/google group team add <group>` | Add the group's users to the current team. |
| `/google group team remove <group>` | Remove the group's users from the current team (never you). |

Direct and nested (indirect) group members are included; only users are
added, never groups. Channel additions only include users already in the team.
An active sync may add removed users again.

### Scheduled team removal (system admins)

`/google group team remove <group>|@all|@user1,@user2 {options}` removes the
group's users, every team member with `@all`, or the listed users, now or on a
date. Unknown usernames are rejected; listed users who are not team members
are skipped. Run `/google group team remove --admin` for the full help.

| Option | Effect |
|---|---|
| `except:[g:<group>,u:<username>,mm_createat_after:YYYY-MM-DD,g_creationtime_after:YYYY-MM-DD]` | Keep Google Group members (including nested), a user, or accounts created in Mattermost or Google on or after the date. |
| `allow_missing:[<group>,...]` | Lets the listed `g:` exemption groups not exist yet. Two weeks before removal, missing groups are reported to the error channel. If one is still missing when warnings are due, they are postponed once to the next day at the configured removal time (even if the group is created sooner); if it is still missing then, the whole removal fails. Other groups must exist. |
| `at:YYYY-MM-DD` | Remove at **Scheduled team removal time** (Stockholm) on that date. |
| `dm:true` | DM users one week before removal (immediately if sooner) and after removal. |
| `contact:@user` or `contact:@usergroup` | Who the DMs refer to; defaults to the creator. Requires `dm:true`. |

Example for a year team, keeping new students and the board:
`/google group team remove @all {except:[g:year-27,g:styrelsen,g_creationtime_after:2027-07-01],at:2027-10-01,dm:true,contact:@helpdesk}`

- You, the contact user, bots, and deactivated accounts are never removed.
  The confirmation lists who would be removed, who is kept by exemptions,
  and who is kept because no Google account creation time was found, as if
  the removal ran now. Everything is re-evaluated when the removal runs.
- `--admin list`, `--admin cancel ID`, and `--admin exclude ID ITEM...`
  (adds exemptions; existing ones cannot be removed) manage scheduled
  removals. `--admin include ID @user...` adds users to a removal of listed
  users before its warnings or removal start. In the System Console, go to
  **Advanced team removal → Scheduled team removal status** to view or cancel
  jobs across teams.
- If the warning could not be sent before the removal time, the removal still
  runs and only the removal DM is sent. A removal that cannot start within 24
  hours of its time is cancelled and reported. Users without a Google account
  are kept when `g_creationtime_after` is used.

### Recurring syncs

| Command | Effect |
|---|---|
| `/google group sync start <group> <YYYY-MM-DD> [--also-invite-to-team]` | Add group users to the current channel now, then on schedule until 23:59:59 UTC on the date. The flag also creates a team sync, run first. |
| `/google group team sync start <group> <YYYY-MM-DD>` | The same for the current team. |
| `/google group sync stop <group>`, `/google group team sync stop <group>` | Stop future additions. |
| `/google group sync list` | Active syncs for the current channel and team, with creator, scheduled Google account, expiry, and last/next run. |
| `/google group sync now` | Run all active syncs for the current channel immediately, without changing schedules or deadlines. |

- Syncs are **add-only**: nobody is removed by a sync or by stopping it, and
  users who leave are added again while still eligible.
- Users added by a later scheduled run, or a channel's `sync now`, receive a
  DM from the plugin bot naming the group and the sync creator. The initial
  run and one-off commands send no DM; a paired channel and team sync can send
  two.
- A sync is stopped automatically at its deadline or when its channel or team
  is archived or deleted. Each target can have one sync per group; stop it to
  change the deadline.
- System admins can view all syncs across teams and stop them under
  **Configured team and channel syncs** in the System Console.

### Usergroup syncs

Configured in the System Console, not by command. Each entry links a
Mattermost `@usergroup` to a Google group; members are added and removed to
match the group (including nested members), minus excluded users. They run
daily at 17:23 Europe/Stockholm, on plugin start, and when the usergroup
settings change, never expire, and use **Delegated administrator email**.
Removing an entry leaves the current membership unchanged. Press **Sync now**
to run the saved configuration immediately.

With **Report usergroup changes instead**, nothing is changed; the bot keeps
one report post per usergroup report channel up to date, plus an `@channel`
alert that is replaced whenever a non-empty report changes and deleted once no
changes remain. Changing the report channel leaves the old report and alert
behind.

### Google Group management

| Command | Effect |
|---|---|
| `/google group manage <group> get` | List the group's direct members (users and groups), visible only to you. |
| `/google group manage <group> add @<username>` | Add the user's Google account to the group as a member. |
| `/google group manage <group> remove @<username>` | Remove the user's direct membership (not yourself). |

Both you and the target user need an account in the organization domain.
Google alone decides whether you may read or change the group, using your own
account (never the administrator or fallback account), so group owners and
managers can use this without admin rights.

### Admin dashboard

With **team and channel operations** enabled, system admins can also use two
actions from the [Admin dashboard](../admin-dashboard/README.md); both show a
preview before anything changes:

- **Remove team members** creates the same immediate or dated removal as
  `/google group team remove`, with the same target and option syntax. It does
  not need to be run from a channel; manage the created removal with the
  slash command.
- **Add Google Group members** adds a group's members to a team or a channel
  once, like `/google group team add` and `/google group add`, with the same
  account matching and size limits. Channel membership is not required.

The dashboard status page shows whether the settings are valid, each feature
switch, whether Google credentials and reporting channels are configured, the
number of configured syncs, and pending scheduled team removals.

## Permissions

| Action | Who can run it |
|---|---|
| Channel `add`/`remove` | Members of the channel with permission to manage its members. |
| Team `add`/`remove` | Team or system admins who are members of the channel they run it in and have permission to add/remove team members. |
| `sync start`, `sync now`, `sync list` | Team or system admins who are members of the current channel. Channel syncs also need channel member-management permission, team syncs need team add permission. `sync list` also needs access to every listed group. |
| `sync stop` | The sync creator or a team/system admin, from the target channel (or any team channel for team syncs). No Google access needed. |
| `@all`, removal options, `--admin` | System admins only; scheduled removals are cancelled if the creator stops being one. |
| Deadline more than one year ahead (UTC) | System admins only. |
| Groups above **Team admin group size threshold** (default 30) | Team or system admins. |
| Groups above **System admin group size threshold** (default 100) | System admins only. |

All commands must be run in an active public or private team channel. The
size thresholds also apply to every scheduled run. Scheduled runs re-check
that the creator is still a team admin, still has the needed Mattermost
permissions, and can still see the group's direct members with their own
Google account; if not, the run is skipped and an error is reported until
access is restored or the sync expires.

### Which Google account is used

- Channel and team operations read the group as the caller's own account in
  the **Organization domain**. Users without one use **Fallback account
  email**. Users listed in **Administrator delegation users** use **Delegated
  administrator email** instead.
- If Google denies reading the full (nested) membership but the caller can see
  the direct members, the read is retried as **Delegated administrator email**.
- Scheduled runs use the account recorded when the sync started (including the
  administrator account if it was needed). If the creator is later added to
  **Administrator delegation users**, their syncs switch to the administrator
  account.

## Configuration

**Error reporting and audit**

- **Error reporting channel**, **Audit channel**: optional; add
  `@f.kth.se-groups-bot` so it can post. Restrict access to the error channel.
- **Audit level** (each level includes the previous ones):
  - **None** (default).
  - **Large actions only**: confirmed operations, including manual syncs, on
    groups larger than the team admin threshold (by group size, not by the
    number of members changed).
  - **Large actions and sync starts/stops**: also syncs added, stopped,
    expired, or removed because their target became inactive, and usergroup
    sync entries added or removed (without the editing admin's identity).
  - **All user actions**: also all other confirmed changes, failed
    confirmations, member and sync list views, sync overview views, and manual
    usergroup runs.
  - **All actions, including scheduled sync changes**: also automatic
    membership changes, including partial ones; unchanged runs post nothing.

**Google Workspace access**

- **Service account JSON key**: the delegated service account's key.
- **Delegated administrator email**: Workspace admin used for usergroup syncs
  and, as described above, channel and team reads.
- **Administrator delegation users**: Mattermost users whose channel and team
  operations always use the administrator account.
- **Organization domain** (default `fysiksektionen.se`): domain for user
  accounts and for group names given without a domain.
- **Alternate Mattermost email domain** (default `f.kth.se`): Mattermost
  addresses in this domain are treated as the same local part in the
  organization domain. If both addresses exist in Mattermost, the exact Google
  address wins. Clear to disable.
- **Group aliases**: e.g. alias `fn` → group `generalsekreterare` makes `fn`
  resolve to `generalsekreterare@<domain>` even if a group `fn` exists.
- **Fallback account email**: account used only to read groups for users
  without an organization address. Never add it to a group.

**Group management**: **Enable group management** (the `manage` commands).

**Team and channel operations**

- **Enable team and channel group operations**: all other `/google group`
  commands and recurring syncs.
- **Team admin group size threshold**, **System admin group size threshold**:
  see [Permissions](#permissions); non-negative, and the system admin value
  must be at least the team admin value.
- **Sync mode**: **Hourly** (default; at minute 23 of every hour) or
  **Continuous**, which runs one team or channel sync at a time in rotation
  (team syncs first), waiting **Continuous sync delay in seconds** (default 10)
  after each, including failures. The sync list shows the minimum cycle length
  (active syncs × delay); slow operations and expired syncs make it longer.
  Mode changes apply without a restart.
- **Channel sync addition DM**, **Team sync addition DM**: required
  placeholders `{{channel}}` or `{{team}}`, and `{{creator}}`; the optional
  `{{group}}` is appended if missing. Empty uses the default text.
- **Configured team and channel syncs**: the system admin overview, grouped by
  team, including expired syncs awaiting cleanup.

**Advanced team removal**

- **Scheduled team removal time** (default `14:00`, Stockholm), **Scheduled
  team removal warning DM** (`{{team}}`, `{{date}}`, `{{contact}}`), and
  **Scheduled team removal DM** (`{{team}}`, `{{contact}}`). Invalid values
  pause scheduled removals and are reported in the server log.
- **Scheduled team removal status**: view and cancel scheduled jobs.

**Usergroup sync**

- **Enable usergroup sync**.
- **Usergroup syncs**: rows of an existing `@usergroup`, a full Google group
  address ending in `@fysiksektionen.se`, and excluded users. Each usergroup
  may appear once.
- **Report usergroup changes instead**, **Usergroup report channel ID**: the
  report-only mode above; the channel is required in this mode.

Example: to keep `@styrelsen` equal to `styrelsen@fysiksektionen.se` except
for a technical account, add a row with usergroup `@styrelsen`, Google group
`styrelsen@fysiksektionen.se`, and that user excluded.

## Reporting and limitations

- Error posts include identifiers such as group, channel, team, entry number,
  and HTTP status; full errors stay in the server log. Notification DM
  failures are reported but not retried, and the membership is kept.
- Disabling a feature pauses its syncs. Deadlines are absolute: a sync that
  expires while disabled does not run after re-enabling.
- Failed scheduled channel and team syncs are retried on their next turn;
  failed usergroup runs after one minute.
- A server interruption right after posting a usergroup alert can leave an
  untracked alert that must be deleted manually.

See [IMPLEMENTATION.md](IMPLEMENTATION.md) for design and internals.
