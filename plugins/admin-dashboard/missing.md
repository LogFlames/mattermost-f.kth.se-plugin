# Operations not yet on the admin dashboard

The dashboard currently supports category sync, international-student sync,
default-channel set and unset (including viewing current defaults), mass-add
to a channel, and Keycloak account creation and inspection. The following operations remain
available through their existing commands or System Console controls, not
through the dashboard.

Composed as of 2026-12-01.

## Selected for future dashboard support

- `/keycloak ban`, `/keycloak unban`, and `/keycloak reset-password`.
- `/keycloak set-login-method`, `/keycloak migrate-to-google` (including
  listing organizational units and reversing a migration), and
  `/keycloak migrate-to-keycloak`.
- `/keycloak delete-user` by email or authentication data, with optional
  Mattermost account deactivation.

## Other operations

- Google usergroup sync configuration and manual **Sync now** in the Google
  Groups System Console settings.
- `/member add` and `/member remove` for team membership.
- `/google group` and `/ggroup` operations for direct group membership,
  team or channel additions and removals, and recurring sync management.
  Configured team and channel syncs can also be viewed and stopped in the
  Google Groups System Console.

`/team join`, `/team leave`, and `/team list` are self-service commands rather
than administrative operations.
