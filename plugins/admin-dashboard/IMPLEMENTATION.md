# Admin dashboard implementation

Provides a central, system-admin-only interface at
`/plug/se.fysiksektionen.mattermost.admin-dashboard/admin` for previewing and
running actions supplied by the Default channels, General, Keycloak, and
Dagblad plugins.
Requires Mattermost 11.11 or later.

Owner plugins serve `/plugins/<owner-id>/admin`; preview/apply actions use the
shared `internal/dashboard` handler, which checks `PermissionManageSystem`, builds a
deterministic preview, stores it briefly, rebuilds it on execute and compares
fingerprints, then audits and reports the result. The dashboard imports owner
manifests to address their plugin IDs and checks each owner's advertised
capabilities before showing any of its actions. Only nonempty owner categories
are rendered, and the first action in General is selected by default (or the
first available action if General is empty). No bot or credentials are owned
by this dashboard.

Currently available actions are category sync, per-user international-student
onboarding re-runs, setting and unsetting default channels, adding team
members to a channel, switching Town Square, changing team URL names,
searching posts by regular expression, creating and inspecting Keycloak
accounts, and previewing or publishing test digests without advancing
scheduled coverage. Post search, like Keycloak inspection, calls a read-only
owner route instead of the preview flow. The `name` input is sent only to
actions that use it, because older owners reject unknown fields.
Dagblad serves its own digest endpoints rather than the shared preview flow. Other commands remain available
through their existing interfaces.
Keycloak account inspection requires a Keycloak plugin version that advertises
the `keycloak_inspect` capability; update both bundles to use it.

Do not run alongside the old monolith. Fresh installs only.

## Operations outside the dashboard

- Keycloak ban, unban, password reset, login-method changes, migrations,
  organizational-unit listing, and account deletion remain slash commands.
- Google Group and usergroup management, including manual sync and stopping
  team or channel syncs, remains in Google Groups commands and settings.
- `/member add` and `/member remove` manage individual team members.
  `/team join`, `/team leave`, and `/team list` remain self-service.
