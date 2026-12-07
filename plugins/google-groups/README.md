# Google Groups

Manage Google Groups with `/google group` or `/ggroup`, and synchronize group
membership with Mattermost teams, channels and usergroups. Requires Mattermost
11.11 or later.

Install webapp dependencies, build with `make -C plugins/google-groups dist`,
then upload and enable the bundle. Configure a delegated service account,
domains, administrator and sync options in the System Console. The
`f.kth.se-groups-bot` posts reports and must be able to post in the report
channel. Group management uses Cloud Identity and the caller's delegated
account; channel sync also reads derived membership through the Directory API.

Group aliases in the System Console supersede the actual lookup: with the
alias `fn` for `generalsekreterare`, commands naming `fn` use
`generalsekreterare` even if a group `fn` exists. Group details confirmations
also show the group description when it is not empty.

The optional audit channel has four cumulative audit levels, plus **None**
(the default) to disable audit posts:

- **Large actions only** records confirmed team or channel operations on a
  group with more members than the team admin size threshold, including manual
  syncs. For a sync of multiple groups, any one group exceeding the threshold
  makes it a large action. The verified group size, not the number of members
  actually changed, is used.
- **Large actions and sync starts/stops** also records configured team,
  channel and usergroup syncs being added or removed, and team/channel syncs
  stopped by expiry or an inactive target. Usergroup configuration changes
  do not identify the administrator who saved them.
- **All user actions** also records other confirmed changes, manual usergroup
  sync runs, group member and sync list views, and sync overview views. Failed
  confirmations and incomplete manual usergroup runs are identified as such.
- **All actions, including scheduled sync changes** also records
  automatic membership changes, including partial changes. Unchanged syncs do
  not produce membership-change posts.

Automatic usergroup syncs include startup and configuration-triggered runs.
Error reporting is separate from the audit level. Clear the audit channel to
disable audit posts entirely; ensure the bot can post to the configured channel.

Do not run this plugin alongside the old monolith: commands and scheduled jobs
overlap. Fresh installs only; configuration and sync state are not migrated.

For channel leave and re-addition policy options, see [readded.md](readded.md).

See the [Google Groups configuration and operations guide](../../README.md#google-groups).
