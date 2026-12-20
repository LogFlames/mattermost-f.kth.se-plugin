# Fysiksektionen Mattermost plugins

Independent customizations for Mattermost 11.11 or later (Default channels
requires Mattermost 12.0 or later):

- [Statistics](plugins/statistics/README.md)
- [Translator](plugins/translator/README.md)
- [Dagsblad](plugins/digest/README.md)
- [General](plugins/general/README.md)
- [Moderation](plugins/moderation/README.md)
- [Notifications](plugins/notifications/README.md)
- [Föhseriet](plugins/fohseriet/README.md)
- [Google Groups](plugins/google-groups/README.md)
- [Keycloak](plugins/keycloak/README.md)
- [Default channels](plugins/default-channels/README.md)
- [Admin dashboard](plugins/admin-dashboard/README.md)

To start a new plugin, copy the [starter template](templates/starter-plugin/README.md).
It is not built, deployed, or checked by CI.

Install only the plugins you need. Keycloak requires default channels for
international default-channel muting and category placement; other Keycloak
features work independently. The admin dashboard uses the corresponding
feature plugin for each action.

On activation, plugins synchronize the display name and description of their
own bot accounts. Externally owned bots reused by a plugin are not modified.

Fresh installations only: configuration, state, bots, and URLs are not
migrated. Do not run these plugins alongside the older monolith, which has
overlapping commands, hooks, and scheduled jobs.

Keycloak (`se.fysiksektionen.mattermost.keycloak`) replaces Identity, and
General (`se.fysiksektionen.mattermost.general`) replaces Message Utilities.
Disable the old plugins before enabling the replacements and transfer settings
manually, including OIDC default-team settings to General onboarding. Old
plugin-scoped jobs and bots are not transferred; invite the new reporting bots
to the configured channels. Coordinate updates to Keycloak, Default Channels,
and Admin Dashboard because their internal plugin IDs have changed.

The old website-publisher settings are not included in these plugins.

Run `npm ci --prefix webapp` once, then `make dist` to build every bundle or
`make -C plugins/<name> dist` for one plugin. Upload each tarball from that
plugin's `dist/` directory in the Mattermost System Console. Run `make test-ci`
and `make check-style` for tests, race checks, lint, and type checking.

For deployment to the configured server, copy `set_secret.sh.example` to
`set_secret.sh` and set the SSH host and admin credentials. Use the HTTPS
Mattermost URL directly: redirects from HTTP can break API requests. Run
`./deploy.sh <name>` for one plugin or `./deploy.sh all` for all plugins.
Use the Node.js version in `.nvmrc` and the Go version specified in `go.mod`.
The script temporarily raises the server's maximum upload size and restores it
afterward.

For a Mattermost server running locally in Docker, copy
`set_secret.local.sh.example` to `set_secret.local.sh` and set `MM_LOCAL_PORT`
to the published Mattermost port plus local admin credentials. Run
`./deploy.sh --local <name>` for one plugin or `./deploy.sh --local all` for all
plugins. Local deployment uses `http://localhost:<port>` by default. For local
HTTPS with a private CA, set `MM_LOCAL_SCHEME=https` and `MM_LOCAL_CA_CERT` to
the CA certificate path in `set_secret.local.sh`. Local deployment does not use
SSH or change the server's maximum upload size. The ordinary deploy command
still targets the configured server. Keep local settings and credentials in
`set_secret.local.sh`; it is gitignored and explicitly allowed for agents to
use for local deployment only. Do not put production credentials in it.

Each plugin's frontend lives in `plugins/<name>/webapp/src`. The root `webapp/`
workspace provides a single dependency lockfile, build and test tooling, and
shared admin controls and factories; each frontend plugin builds its own
independent webapp bundle and on-demand chunks. Keep all files in the packaged
`webapp/dist` directory together. Webpack tree-shakes the TypeScript source
shipped with `mattermost-redux` rather than its CommonJS output.
`plugins/package.json` defines
the frontend package boundary used by the shared lint tooling; dependencies
are installed only in `webapp/`.

To test packaged chunk loading locally, build the keycloak, general, moderation and digest
plugins, then run `npm run test:plugin-bundles --prefix webapp`. The test serves
the archives under a Mattermost subpath and loads their settings together.

Feature switches default to off. Enable each plugin in Mattermost and the
desired features in its System Console settings. The server plugins provide an
optional error-reporting channel and, where applicable, an audit channel;
their bots must be able to post there. The webapp-only dashboard reports
through its feature owners instead. Error-channel posts include available
identifiers, configuration entry numbers, and HTTP status codes; full errors
remain in the server log. Restrict access to the error channel accordingly.
Diagnostic debug messages use the Mattermost server log rather than a plugin
channel; set the relevant Mattermost log level to Debug to see them.
Queued work pauses while its feature is disabled and resumes when enabled.
Google Group sync deadlines remain absolute: a sync that expires while
disabled is not run after re-enabling, and disabling does not extend its authorization.

## Keycloak Integration

The `/keycloak` command requires system management permission. Its desktop
autocomplete suggestion is restricted to system admins; command lists and some
clients may still display it to other users. Execution remains permission-checked.
Configure **Moderation log channel** under **Keycloak** in the Keycloak plugin to record successful Keycloak
ban and unban decisions, including the ban reason. Ensure the plugin bot can post
in that channel; clear the selection to disable the log. A ban deactivates the Mattermost
account, while an unban does not reactivate it. Log delivery failures are reported
to the command issuer and the server log.

`/keycloak get @user` displays the user's Mattermost authentication service and
auth data alongside their linked Keycloak profile and all its attributes. It
matches Keycloak's `mattermostID` against the Mattermost auth data and shows the
result only to the caller.

`/keycloak set-login-method @user google|saml` sets Google/OpenID or Keycloak/SAML
authentication when both providers have an account for the Mattermost
authentication ID. This enables Keycloak's Mattermost
login permission for SAML and disables it for OpenID, including when the
requested method is already selected.

`/keycloak delete-user by-email <mattermost-email> [--also-deactivate]`
permanently deletes the Keycloak account whose `mattermostEmail` attribute
matches. `/keycloak delete-user by-authdata @user [--also-deactivate]` matches
the Mattermost user's auth data against Keycloak's `mattermostID` instead.
The optional flag also deactivates the Mattermost user; the email form resolves
that user by email. Without it, a user still using SAML can no longer log in
through Keycloak.

`/keycloak migrate-to-google create-kth` and `bind` default to Google/OpenID;
the optional final `--keep-mamo-login-through-keycloak` flag keeps Keycloak/SAML.
`create-external` defaults to Keycloak/SAML; use the optional final
`--force-mamo-login-through-google` flag to select Google/OpenID instead.
Keycloak's Mattermost login permission is enabled for SAML and disabled for
Google/OpenID. `/keycloak migrate-to-keycloak` migrates in the other direction.
Migration notification examples state the resulting method and permission; configured
templates are preserved, and `{{account}}` is the full Google email address.
`{{login_instructions}}` inserts instructions for the actual login path: external
accounts use the KTH button with their `@fysiksektionen.se` account, KTH accounts
use the KTH button directly, and accounts retaining SAML can still use their
existing SAML login. Existing templates using `{{login_method}}` remain supported;
templates without either placeholder have the appropriate instructions appended.
Review existing customized templates for login instructions before sending them.

## Message statistics

Install the separate [Message statistics plugin](plugins/statistics/README.md).
Signed-in users can open `/plug/se.fysiksektionen.mattermost.statistics/stats` to compare
message counts, character totals, and characters per message. Filter by team or public
channel and select users individually, by channel membership, or by thread authors.
Press **Show** to load results. The URL preserves the filters for sharing.

Defaults to **All time** and cumulative totals; **Per day** shows daily counts.
Days use UTC. Deleted and system posts are excluded. Custom ranges allow up to
366 days, with a maximum of 200 users per query.

All/team totals include private channels, and **Include DMs** adds all selected users'
direct and group messages. Channel selectors only list active public channels across
all teams; thread selection requires read access. Reports return aggregates, not message text.

## Translator

Install the separate [Translator plugin](plugins/translator/README.md).

The Translator module uses a configurable Mistral model to translate configured
Mattermost posts and posts marked with the `english` reaction. The
`translator-bot` account must be a member of a channel for the module to
process reactions, but this is not required for explicitly configured channels. Automatic translations can be replies or direct messages.

Configure the Mistral API key and model, the dictionary text,
system and user prompts, and optional test/error and audit channel IDs in the
Mistral and Translator settings. The model selector loads chat models from `/models`
using the saved key and shows context, capabilities, and pricing when provided.
Reasoning levels follow Mistral's documentation, since `/models` does not list them.
Large 4 defaults to `low`; it cannot disable thinking. Save to apply changes.
The default model is `ministral-14b-2512`. Requests allow 4 minutes; translations
include final-answer text only.
System prompt, user prompt, and dictionary are required when a translation is
requested. Copy the current dictionary post into **Dictionary** under **Translation** and
save; the bot no longer reads that post. Errors are written to the Mattermost
log, posted to the test/error channel when configured, and reported to the
requesting user in the configured reply or direct-message context.
When an audit channel is configured, successful translations are recorded by
post and channel ID without copying the translated text.

## Google Groups

Install the separate [Google Groups plugin](plugins/google-groups/README.md).
Its audit level controls whether the optional audit channel receives only large
actions, sync lifecycle events, all user actions, or automatic sync changes;
**None** (the default) disables audit posts.
See the [audit level details](plugins/google-groups/README.md).

Under **Google Workspace access**, configure **Service account JSON key** with a service
account authorized for domain-wide delegation and the Google Directory API
`admin.directory.group.readonly` and `admin.directory.user.readonly`, and Cloud
Identity API `cloud-identity.groups.readonly` and `cloud-identity.groups`
scopes. Enable the Cloud Identity API for the service account's Google Cloud
project.
Group reads are delegated to the invoking user's account in the configured
**Organization domain**. Mattermost users without an
organization address use **Fallback account email** for
group reads. Select Mattermost users in **Administrator delegation users**
and configure **Delegated administrator email** to automatically use
that admin account for their channel operations instead. Other users still use
their own or the fallback account. Google Group management always uses the
caller's own organization account, never switching to admin or fallback
delegation. `/google group manage` resolves groups, reads direct members, and
adds or removes members through the Cloud Identity API, so Google Groups
owners and managers can manage groups without Directory API group permissions.
For channel operations, the plugin reads the group and its direct and indirect
members through the Directory API using the delegated account. If Google
denies that read, the plugin checks direct-member access with Cloud Identity
using the same account, then retries the Directory read using the configured
admin email. Other errors are not retried this way.

Under **Usergroup sync**, in **Google usergroup syncs**, configure an existing Mattermost
`@usergroup`, a full Google group address ending in `@fysiksektionen.se`, and
any excluded Mattermost users. Each usergroup may appear only once. These
syncs use the configured admin email directly, include indirect Google group
members, and run daily at 17:23 Europe/Stockholm time, on plugin startup, and
when relevant usergroup sync settings change, without an expiry date.
Matching uses the same email rules as channel syncs. Members absent from the
Google group and excluded users are removed from the usergroup; removing a
configuration entry does not change existing membership. Errors are logged
and scheduled or setup runs are retried after one minute. Mattermost 10.7 or later is required for
usergroup membership changes.
Use **Sync now** next to the usergroup matrix to run the saved configuration
immediately; save any edits first.

To report changes for manual application instead, enable **Report usergroup
changes instead** and set **Usergroup report channel ID** to the destination
channel ID. The plugin bot posts one report per channel and updates it only
when its contents change. A separate `@channel` alert is posted whenever a
nonempty report changes, replacing the previous alert. When no changes remain,
the existing report is updated and the alert is deleted; no new report or
alert is created. If calculating changes fails, the previous report and alert
are left intact. Report and alert errors are logged, and scheduled or setup
runs are retried. Changing the destination leaves the previous report and
alert in their old channel. A server interruption between posting an alert and
saving its ID can leave an untracked alert that must be deleted manually.

Team and channel syncs default to the hourly schedule. To cycle continuously
through them instead, under **Teams and channels**, set **Sync mode**
to Continuous and configure **Continuous sync delay in seconds** (default 10,
minimum 1). The delay starts after each scheduled
operation finishes, including failed attempts. Syncs are attempted in rotation,
with team syncs ordered before channel syncs in each cycle. Configuration
changes take effect without restarting the plugin. Initial and manual syncs
remain immediate and are not subject to this delay. Usergroup syncs keep their
daily schedule in either mode. The sync list and admin overview show the minimum
continuous cycle length, calculated from the current number of active team and
channel syncs across all teams multiplied by the delay. Operation times and
expired syncs awaiting cleanup can make a cycle longer. In continuous mode,
the sync list also shows this interval rounded up to whole minutes.
Continuous sync lock contention is reported after 10 minutes and only once
until the worker acquires the lock. The worker keeps retrying in the meantime.

Cloud Identity's direct membership listing is used to check access, not to
expand nested groups: its [transitive membership API](https://docs.cloud.google.com/identity/docs/reference/rest/v1/groups.memberships/searchTransitiveMemberships)
requires permission to view all transitive memberships and a qualifying Google
Workspace or Cloud Identity edition. The plugin uses the resulting Directory
membership list with the Mattermost API to change channel membership; it does
not add users to Mattermost through Cloud Identity.

`/ggroup` is an alias for `/google group` in all commands below.
In these commands, group names may omit the domain; the configured
organization domain is appended (for example, `team` becomes
`team@fysiksektionen.se` with the default domain). Full group addresses remain
supported. **Alternate Mattermost email domain** under **Google Workspace access** defaults to
`f.kth.se`. User addresses in that domain are treated as the same local part in
the configured organization domain for `/google` delegation, group management,
and channel membership matching. Clear the setting to disable the mapping.
When both addresses exist in Mattermost, channel operations prefer the exact
Google member address.

System or team admins can run these commands. The creator can also stop their
sync, even if they later lose admin or Google Group read access, from the
target channel (channel sync) or an active channel in the team (team sync).

- `/google group sync start <group-email> <YYYY-MM-DD>` previews the group and opens a
  confirmation dialog. On confirmation, active group members with a matching
  Mattermost account who already belong to the channel's team are added to the
  channel. It syncs immediately, then on the configured schedule through
  23:59:59 UTC on the deadline date.
  Team admins can choose a deadline up to one year from the current UTC date;
  only system admins can choose a later deadline.
- `/google group sync start <group-email> <YYYY-MM-DD> --also-invite-to-team`
  also creates a team sync.
  The team invite runs before the channel sync so newly added team members can
  also be added to the channel during that run.
- `/google group sync stop <group-email>` confirms and stops future additions.
  Existing channel members are never removed by sync or by removing a sync.
- `/google group sync list` shows active syncs for the current team and channel.
- `/google group sync now` previews and immediately runs all active syncs
  for the current channel, without changing their schedules or deadlines.
- `/google group team add|remove <group-email>` confirms and adds or removes
  matching group users from the current team once.
  `/google group team sync start <group-email> <YYYY-MM-DD>` starts an
  add-only team invite sync, and
  `/google group team sync stop <group-email>` stops future invites. Team syncs
  also run immediately when started, then on the configured schedule.
  Both channel and team syncs stop at the deadline and never remove members
  automatically.

After the initial channel sync, each user added by a scheduled or manual sync
receives a bot DM identifying the Google Group and naming the sync creator. This includes
first-time additions as well as users added back after leaving; the plugin does
not track departures. Team syncs similarly notify users added by later scheduled
syncs. Configure the separate messages under **Teams and channels**: channel
messages require `{{channel}}` and `{{creator}}`, and team messages require
`{{team}}` and `{{creator}}`. The optional `{{group}}` placeholder gives the
Google Group address; if omitted, the address is appended. An empty message
uses the default. Initial syncs and one-off additions do not send these DMs.
Notification failures are reported as operational errors; membership remains
in place and the DM is not retried.

Channel sync includes users with direct or indirect (nested-group) memberships;
only user members are added, never groups. Manual syncs use the requesting
admin's delegated account, subject to the admin retry described above. Scheduled
syncs use the account recorded when the sync was created, including the admin
account if it was needed for the initial read. Sync creation and every manual
or scheduled run check the creator's own organization account for direct-member
access. Scheduled syncs pause if the creator loses that access or the required
admin permissions, or if a recorded account changes. Channel sync creation and
manual runs also require the appropriate channel member-management permission;
scheduled channel syncs pause if the creator loses it. Team add/remove, sync
start, and sync list commands require a team admin, the relevant Mattermost
team membership permission, and membership in the active public or private
channel used as the team context. Sync listing also requires access to every
listed group. Sync stop requires the creator or a system/team admin, and does
not require the team membership permission used to add members.
The sync list identifies starters by `@username`; start confirmations and
reports also identify the creator's Mattermost user ID and the Google account
used for scheduled runs.
System admins can view and stop configured syncs across teams in the Google Workspace
Integration settings. The overview groups syncs by team, with team syncs above
channel syncs, and includes expired records awaiting cleanup. Stopping a sync
requires confirmation and leaves existing members in place.
If a sync creator is promoted to use the configured delegated admin account,
their scheduled syncs switch to that account while still checking the creator's
direct group access.

Sync-stop confirmations identify the target and verify the stored sync record
has not changed; stopping does not require Google Group read access. Other
confirmations show the group name and address, member count, first five members
alphabetically by email, and channel name. They expire after five minutes, and
Google Group membership is rechecked before applying them. The dialog's
required, preselected "Account permission" option is otherwise unnecessary;
Mattermost mobile requires a value to submit the dialog. It does not grant
permission. Google HTTP 408, 429, and 5xx responses are retried up to five
attempts with exponential back-off, honoring `Retry-After` up to a four-second
cap; 403 responses are not retried. Failed scheduled syncs are logged and
retried on their next scheduled turn.

`/google group add <group-email>` and `/google group remove <group-email>` add or remove
matching direct and indirect Google Group users from the current channel once,
without changing Google Group membership or sync configuration. They require
confirmation, Google read access, and the appropriate channel member-management
permission. Groups above the configurable team-admin
threshold (default 30 members) require a system or team admin; groups above
the system-admin threshold (default 100) require a system admin. Thresholds
must be non-negative, and the system-admin threshold must be at least the
team-admin threshold.
These limits also apply to sync additions, removals, and runs. You cannot remove
yourself. An active sync may add removed members again.

`/google group manage <group-email> get` lists all direct members, including
directly nested groups, without expanding those groups. The result is visible
only to the caller. Google determines whether the caller can read the group.

`/google group manage <group-email> add/remove @<username>` adds or removes
the selected Mattermost user's Google account directly in Google Groups after
confirmation. Both the caller and target must have accounts in the configured
organization domain. Google decides whether the caller can change that group;
the plugin does not use group settings to infer permission. Only Google users,
not groups or the configured fallback account, can be added; removal applies
only to direct user membership. You cannot remove yourself, including through
another address for the same Google account. Removal requires Google Directory
access to verify both accounts.

## Default channels

Enable **Enable default channels** under **Default channels** in the plugin settings. Team admins
(including system admins) can run:

- `/default_channel set`: make the current public or private channel a default
  for its team and queue a one-time addition of all active team members, including
  guests. An ephemeral message confirms completion. Repeating `set` is a no-op.
- `/default_channel unset`: stop automatic additions without removing members or
  changing sidebar categories.
- `/default_channel list`: list this team's active default channels and their
  current Mattermost default categories (`Channels` when no category is set).
  Town Square appears separately as a built-in team channel managed by Mattermost,
  even if it isn't in the plugin config.

New team members are added automatically. Additions run in the background, retry
failures, and resume after restarts. Archived channels, deactivated users, and
users who have left the team are skipped. Mattermost membership restrictions still
apply; failed additions are logged and remain pending rather than reporting success.
Disabling the module pauses pending work and ignores new join events. Members may
leave channels after being added; membership is not continuously enforced.

Select teams under **Hide join and leave messages in default channels** to enable
Mattermost 12's native setting for their default channels, including Town Square.
The setting is applied when a team is selected or a channel becomes a default
in a selected team. Failures are reported and retried, including after restarts;
pending updates pause while default channels are disabled. Removing a team or
default channel leaves its native setting unchanged. Later manual changes are
not overridden unless the team or channel is selected again. Mattermost hides
existing membership messages rather than deleting them.

In the System Console, Add and Remove only edit the draft. Press **Save** to
persist the channel list and queue a backfill for newly added defaults. Leaving
without saving discards the draft. If queueing fails after the config is saved,
press Save again to retry; retries preserve running and completed backfills.
Slash commands still apply immediately. Startup does not backfill existing defaults.

Defaults are stored as a flat channel-ID list in `DefaultChannels_Custom`.
Configure categories in Mattermost's channel settings. Existing members' personal
placement is not changed by adding them again. Avoid simultaneous System Console edits and commands,
since the server's configuration API does not support compare-and-swap updates.

## Default channel category synchronization

Requires Mattermost 12.0.0+, a reachable `ServiceSettings.SiteURL`, and the Go version in `go.mod`.

**Enable category placement on team join** under **Category synchronization** is disabled by default
and requires **Enable category synchronization**. When a user joins a team, their
joined channels with a default category are queued for placement in
that category, including Mattermost's built-in default channels. This setting is
independent of the Default Channels module and does not cancel already queued
jobs when disabled; those jobs pause until the fix is enabled again. Failures
to look up channels or queue jobs are logged.
International onboarding's configured-channel placement is controlled separately.

Changing a channel's default category moves it for all members, overriding Favorites
and personal placement, then deletes affected custom categories with no active channels.
Archived channels are kept and fall back to Channels if restored. Clearing the default
moves the channel to Channels. Sync runs in the background, retries failures, and
resumes after restarts; it does not enforce placement continuously. Team admins can run
`/force_sync_categories` to apply existing defaults to all members of all active public
and private channels in the current team, with the same placement and cleanup behavior.
It also removes empty custom categories matching archived channels' defaults, including
categories containing only archived channels. Archiving or leaving a channel removes its
matching default category for affected users when it has no other active channels.
Built-in and unrelated categories are retained; cleanup retries failures. Empty categories
whose former default was cleared or renamed cannot be identified from archived channels.
An ephemeral completion report shows channels moved (including member-sidebar moves)
and categories created/deleted. Counts track successful operations; a crash between a
change and saving its count can undercount.

Startup ensures `f.kth.se-channels-bot` exists with `system_admin`. REST requests use
short-lived bot sessions; tokens stay in memory and existing access tokens are untouched.
Concurrent manual sidebar edits can race with synchronization, including empty-category deletion.

## Team leave cleanup workaround

When **Enable team leave cleanup** is on in the General plugin, for
server-initiated team leaves, the plugin webapp applies Mattermost's per-channel
client cleanup and clears remaining stale post-order lists. This works around a
Mattermost 11.11 issue when rejoining without a reload. It only applies while the
plugin webapp is loaded; it does not make additional channel-leave API requests.

* Issue related to this: https://github.com/mattermost/mattermost/issues/40273

Team and member commands, `/mass_add` and team leave cleanup are provided by the
[General plugin](plugins/general/README.md).

Verify with `go test -race ./...`, `go vet ./...`, and `make dist`.
