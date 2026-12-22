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
- `server/google_sync_notification.go`: addition DMs.
- `server/google_groups_http.go`: System Console overview and usergroup
  **Sync now** endpoints.
- `server/groupapi`: Directory and Cloud Identity snapshot readers.
- `webapp/src/components`: custom System Console settings.
