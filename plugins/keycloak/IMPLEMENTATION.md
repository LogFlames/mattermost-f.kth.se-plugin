# Keycloak implementation and operation

`server/account_migration.go` coordinates cross-system account changes.
`server/migrationnotice` renders notification templates and login instructions;
the plugin owns delivery and authorization.

## Layout and constraints

- `server/keycloak.go` holds the Keycloak client: the admin endpoint
  (`keycloakURL`) and realm (`mattermost`) are compile-time values; tokens use
  the client-credentials grant with **Client ID** and **Client secret**.
- `server/keycloak_command.go` implements `/keycloak`; `ExecuteCommand` in
  `server/main.go` gates `migrate-to-*` on `MigrationEnabled` and all other
  subcommands on `KeycloakEnabled`. Both require `PermissionManageSystem`.
- `server/admin_dashboard.go` serves the shared `internal/dashboard` handler
  for `keycloak_new_user`, `keycloak_inspect`, and `international_onboarding`.
  Dashboard account creation is always domestic; `/keycloak new-user` creates
  international accounts only when `KeycloakAllowInternationalCreation` is set.
- `server/keycloak_account_operations.go` holds the plan/apply cores shared by
  `/keycloak reset-password`, `ban`, `unban`, `set-login-method`, and
  `delete-user`; `server/account_migration.go` does the same for
  both migration directions. Plans only read; `keycloakPrecondition` errors are
  safe to show, while other errors are logged. Results carry the command text, a
  safe dashboard summary, the command audit line, and an applied/not
  applied/partial outcome.
- `server/admin_dashboard_accounts.go` exposes those cores as the dashboard
  actions `keycloak_reset_password`, `keycloak_ban`, `keycloak_unban`,
  `keycloak_set_login_method`, `keycloak_delete` (gated on `KeycloakEnabled`)
  and `keycloak_migrate_google` and `keycloak_migrate_keycloak` (gated on
  `MigrationEnabled`). They are serialized by a process-local lock, re-plan at
  apply time, and return generated passwords only in the dashboard `secrets`
  result. Migration to Google previews the command's post-creation conflict
  checks read-only.
  Migration to Keycloak previews the Mattermost user creation (`prep`) or
  the Keycloak profile and SAML login changes (`create`, `bind`, `update`).
  `GET /admin/keycloak-org-units` lists migration org-unit keys, and
  the status page reads only local configuration.
- The `f.kth.se-keycloak-bot` bot posts migration notifications, moderation
  logs, audits, and error reports.
- Migration preparation rejects deactivated accounts and Google IDs already
  associated with a banned OpenID account.
- Default-channel muting and category placement call the
  [default channels plugin](../default-channels/README.md); other features do
  not depend on it. Default-team onboarding lives in the
  [General plugin](../general/README.md).
- Fresh installs only; configuration and queued jobs are not migrated. Do not
  run alongside the old monolith.

## International-student onboarding

`server/onboarding_saml_internationals.go` runs inline when a SAML user is
created; there are no automatic retries. It first checks Keycloak's
`isActuallyInternational` attribute. If the lookup fails, onboarding is
skipped with no side effects and the error is reported with the user ID only;
non-international users are left unchanged. For international users,
`applyInternationalOnboarding` runs these idempotent steps and records each
step's outcome (succeeded, partial, or failed): add to the English and Swedish
teams, add to the international channels and queue category placement, track
the user in `InternationalStudents_Users`, and mute default public channels in
the Swedish teams except allowlisted English channels. Steps stop when the
feature (or the requesting surface) is disabled.

Recovery is per user, never per team. System admins re-run the full
onboarding, including the Keycloak check, from the admin dashboard action
`international_onboarding` (`server/admin_dashboard_internationals.go`). The
preview lists detectable team, channel, tracking, category, and mute changes,
default channels whose membership is still pending (muting fails until the
user joins them), and always a `rerun` entry for an international user, so a
user with no detectable differences can still be re-onboarded. Applying
re-runs every step. A not-international preview has no changes and applies
nothing. When
`InternationalStudents_ForceSyncCommandEnabled` and onboarding are both on,
`/force_sync_internationals @username`
(`server/onboarding_internationals_rerun.go`) does the same; otherwise the
command is unregistered. A manual re-run fails without side effects if the
Keycloak lookup fails and does nothing for non-international users. Re-runs
are audited with requester, user, and outcome, and partial failures are
reported to the error channel. Muting in newly joined Swedish teams waits for
default channel membership; re-run later if muting is reported as failed.
