# Keycloak

Provides `/keycloak` account management and Google migration,
international-student onboarding, and `/force_sync_internationals`. Requires
Mattermost 11.11 or later.

Install webapp dependencies, build with `make -C plugins/keycloak dist`, then
upload and enable the bundle. Configure Keycloak credentials, onboarding teams
and channels, and any migration credentials in the System Console. The
`f.kth.se-keycloak-bot` sends migration notifications and optional moderation logs;
ensure it can post in the configured log channel.

Default-channel muting and sidebar category placement require the
[teams and channels plugin](../team-channels/README.md). Dependency failures
are logged and queued onboarding work is retried. Other Keycloak features do
not require that plugin. Default-team onboarding is now in the
[General plugin](../general/README.md). Do not run alongside the old
monolith. Fresh installs only; configuration and queued jobs are not migrated.
For category placement, enable both the teams and channels plugin and its
category synchronization feature. Disabled dependencies leave onboarding
retry jobs pending until they become available.

`/keycloak new-user` creates domestic accounts only, unless **Allow
international account creation** is enabled in the Keycloak settings. The
admin dashboard always creates domestic accounts.

Deactivated Mattermost accounts cannot be migrated or unmigrated with
`/keycloak`; reactivate an account before migrating it. Migration preparation
also rejects Google IDs already associated with a banned OpenID account.

See the [Keycloak configuration and migration guide](../../README.md#keycloak-integration).
