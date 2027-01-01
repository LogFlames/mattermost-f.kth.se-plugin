# Google Groups implementation

## Google API access

- All Google requests use a domain-wide delegated service account token for a
  chosen subject (caller, fallback, or delegated administrator). The plugin
  owns subject selection and request authorization; `server/groupapi` only
  reads group snapshots.
- Channel and team operations read membership with the Directory API
  (`members?includeDerivedMembership=true`), which returns the flattened
  member list including nested groups. Direct-member access checks and
  `manage get` use Cloud Identity memberships.
- When the full Directory read is denied but Cloud Identity shows that the
  caller can list direct members, the read is retried as the delegated
  administrator. Other errors are not retried this way. The account actually
  used is stored with each sync.
- `manage add/remove` always use the caller's own account through Cloud
  Identity, so Google's group settings decide authorization. The caller and
  target are verified as active organization users with a Directory users
  lookup (`viewType=domain_public`); bots and the fallback account are
  rejected, and self-removal is blocked.
- Email matching maps the alternate Mattermost domain to the organization
  domain; if both addresses exist in Mattermost, the exact address wins.
- `internal/googlehttp` retries HTTP 429 for every method and 408/5xx only for
  idempotent methods (GET, HEAD, OPTIONS, PUT, DELETE): at most five attempts,
  exponential backoff from 500 ms capped at 4 s, honouring `Retry-After` up to
  4 s. Other 4xx responses, including 403, are not retried.

## Confirmations

Every change is a two-step operation. The command stores a plan under
`google_group_confirmation_<id>` with a five-minute KV expiry and shows the
group, its description, member count, and the first five members
alphabetically. On confirmation the plan is consumed atomically, so it runs
only once; the group is re-read and permissions and size thresholds are
checked again. Commands with arguments echo "You just sent:" as an ephemeral
post so the original command stays visible.

## Sync state and scheduling

- Each team or channel sync is one KV record under `google_group_sync_`,
  keyed by team, channel (empty for team syncs), and group. It stores the
  creator, the Google account used, the absolute UTC deadline (end of the
  chosen date), and last-run information. Updates use atomic compare-and-set.
- Deadlines are absolute: disabling the feature pauses work but neither
  extends authorization nor runs expired syncs on re-enable. Expired syncs and
  syncs whose target became inactive are deleted and audited by the worker.
- A cluster mutex (`google_groups_sync`) serializes sync work, confirmations,
  and usergroup runs across servers. In continuous mode, lock contention
  lasting over ten minutes is reported once.
- **Hourly** mode runs every sync at minute 23 UTC. **Continuous** mode keeps
  a cursor in `google_continuous_sync_state` and processes one sync per step,
  team syncs first, sleeping the configured delay after each. A channel sync
  started with `--also-invite-to-team` stores two records.
- Each scheduled run re-checks the creator's team admin status, Mattermost
  permissions, Google direct-member access, and size thresholds; failures skip
  the run, are reported, and are retried on the next turn. If the creator is
  added to **Administrator delegation users**, runs switch to the
  administrator account.
- Channel syncs only add existing team members; team syncs skip bots. Addition
  DMs are sent only by scheduled runs and `sync now`; DM failures are reported,
  not retried, and never roll back membership. No departure history or opt-out
  is stored, which is why syncs re-add users who leave.

## Usergroup sync

- Runs as the delegated administrator daily at 17:23 Europe/Stockholm (last
  run date in `google_usergroup_daily_sync_date`), on activation, and on
  configuration changes. Failures are retried after one minute.
- Group addresses must end with `@fysiksektionen.se`; validation fixes this
  independently of **Organization domain**.
- In report-only mode the report post ID is stored per channel under
  `google_usergroup_report_` and the alert under `google_usergroup_alert_`.
  The alert is replaced when a non-empty report changes and deleted when it
  becomes empty. If the server stops after posting an alert but before saving
  its ID, the alert is untracked and must be deleted manually.

## Scheduled team removal

- `server/scheduledmembership` holds command-independent parsing, schedules,
  exemption rules, and DM templates; `server/team_removal*.go` applies them to
  team removal. Other membership commands can reuse the package.
- Jobs are stored under `google_group_scheduled_membership_job_<id>`; states
  are `pending` → `notifying` → `notified` → `applying` → deleted. A worker
  wakes at the next notice or removal time (at most hourly) and on
  configuration changes, and holds the shared `google_groups_sync` lock while
  processing batches of about 15 seconds.
- Each phase first lists candidates and stores pages of 100 user IDs under
  `google_group_scheduled_membership_page_<id>_<n>`, then saves the job state
  that references them. Each page marks `PageStarted` before side effects and
  updates counters after it. Every user is re-checked (active, member, not the
  creator, not a bot) and exemptions are reloaded each batch, so `exclude`
  takes effect for unprocessed users. Warnings are at least once; removal DMs
  at most once.
- Listed-user removals store selector `@users` and resolved user IDs in
  `Targets`, so renames do not change the selection. `include` only changes
  `pending` jobs, re-checked under the lock when confirmed, because each phase
  snapshots its candidates; users added later would miss the warning.
- `allow_missing` marks `g:` exemptions (`Item.AllowMissing`) that may be absent
  when scheduling; only a Google 404 is tolerated, and the preview treats them
  as empty. The worker reads exemptions before starting a phase and fails
  closed: while a group is missing no warnings or removals happen and the job
  stays unstarted, so it expires 24 hours after its time if the group never
  appears. Two weeks before removal (one week before the warning time, also without
  `dm:true`) the worker reports still-missing allowed groups once to the error
  channel (`MissingGroupsChecked`), without affecting the job. At warning time a
  missing group blocks the warnings too, so nobody is warned who may turn out
  to be exempt: the warnings are postponed once to the next day at the configured removal time (`WarningRetryAt`; they are not sent earlier even if the group appears,
  with an error report), and if the group is still missing then the whole
  removal fails and the creator is told. These reports state the retry or
  cancellation time and are posted with the job ID; when the group appears
  (`MissingGroupsReported`) an audit post confirms that the schedule resumes.
  A group missing at removal time is reported once as waiting. Exemptions added later with `exclude` do not support the flag.
- Users who left the team are skipped, not failures, including when a removal
  fails because the user left after the membership check.
- `Next` decides the step: once the removal time is reached, unsent warnings
  are skipped. A job that has not started removing expires 24 hours after its
  time; a started removal may finish within seven days.
- All Google reads (group members including nested groups, account creation
  time) use **Delegated administrator email**. A Google error aborts the batch
  and retries after five minutes; users without an organization address or
  Google account are counted as unknown and kept.
- The confirmation preview uses the same decision as the worker. When any
  member depends on `g_creationtime_after`, it lists all Workspace users once
  (`users.list`, `customer=my_customer`, primary emails and aliases) instead of
  looking each member up; the worker looks users up one at a time per page.
- Invalid removal settings are stored as `teamRemovalSettingsError` in the
  configuration rather than returned from `OnConfigurationChange`, so the
  plugin remains configurable; dated jobs fail closed until fixed.
- Jobs are cancelled with a report when the creator is no longer an active
  system admin or the team is no longer active. Completion is audited at the
  syncs level (`large` for `@all`) and summarized to the creator by DM.

## Admin dashboard

`server/admin_dashboard.go` serves `/admin/*` through `internal/dashboard`.
Both actions require `ChannelSyncEnabled`. Execution holds the process-local
`adminActionLock` and the `google_groups_sync` cluster mutex, so Build and
Apply run together under the same lock as confirmations and workers. Build
passes its state (the prepared removal job, team, channel, audit level) to
Apply in the same request.

- `google_team_removal` reuses `parseTeamRemovalSelector`,
  `teamRemovalAccessMessage`, `prepareTeamRemoval`, and `saveNewTeamRemoval`
  with the command, and `scheduledmembership.NewOptions` validates the
  options with the same rules as `ParseOptions`. Jobs have no channel ID. The
  preview lists the users the worker would remove now; apply only saves the
  job (`queued`).
- `google_group_add` reads the group with derived members using the
  command's acting account and checks permissions and size thresholds like
  the command. It classifies members with `googleGroupAddCandidate` and adds
  them with `addGoogleGroupChannelMember` or `addGoogleGroupTeamMember`; syncs
  use the same helpers.
- The status reads only configuration and KV state: sync records, scheduled
  removal jobs, and the usergroup report alert.

## Reporting

`server/reporting.go` wraps `internal/reporting`: error posts contain safe
identifiers and Google/Mattermost HTTP status only, identical reports are
deduplicated for a minute, and full errors are logged. Audit posts are
filtered by the cumulative audit level; for operations covering several
groups, one group above the team admin threshold makes the action "large".

## Code layout

- `server/google_groups.go`: commands, permission checks, group and alias
  normalization, account selection.
- `server/group_confirmation.go`: confirmation plans and execution.
- `server/group_sync_worker.go`, `server/google_continuous_sync.go`: scheduled
  team and channel syncs.
- `server/google_usergroup_sync.go`: usergroup sync and reports.
- `server/google_sync_notification.go`: addition DMs and shared DM helpers.
- `server/team_removal*.go`, `server/scheduledmembership`: scheduled team
  removal.
- `server/google_groups_http.go`: separate System Console reads for configured
  syncs and scheduled team removals, plus stop, cancel, and usergroup **Sync
  now** actions.
- `server/admin_dashboard.go`: admin dashboard actions and status.
- `server/groupapi`: Directory and Cloud Identity snapshot readers.
- `webapp/src/components`: custom System Console settings.
