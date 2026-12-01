# Google Groups

Manage Google Groups with `/google group` or `/ggroup`, and synchronize group
membership with Mattermost teams, channels and usergroups. Requires Mattermost
11.11 or later.

Install webapp dependencies, build with `make -C plugins/google-groups dist`,
then upload and enable the bundle. Configure a delegated service account,
domains, administrator and sync options in the System Console. The
`f-google-groups` bot posts reports and must be able to post in the report
channel. Group management uses Cloud Identity and the caller's delegated
account; channel sync also reads derived membership through the Directory API.

Do not run this plugin alongside the old monolith: commands and scheduled jobs
overlap. Fresh installs only; configuration and sync state are not migrated.

See the [Google Groups configuration and operations guide](../../README.md#google-groups).
