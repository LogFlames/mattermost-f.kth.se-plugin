# Admin dashboard

Provides a central, system-admin-only interface at
`/plug/se.fysiksektionen.mattermost.admin-dashboard/admin` for previewing and
running actions supplied by the teams/channels, identity, and digest plugins.
Requires Mattermost 11.11 or later.

Install webapp dependencies, build with `make -C plugins/admin-dashboard dist`,
then upload and enable the bundle in Mattermost. Each action requires its
corresponding feature plugin; unavailable or incompatible plugins are reported
in the UI. Enable the desired owner features in their plugin settings.
Open it from **Admin dashboard** in the dashboard's System Console settings.
The feature plugin authorizes and executes every action and stores its own
short-lived previews. No bot or credentials are owned by this dashboard.

Currently available actions are category and international-student sync,
setting and unsetting default channels, adding team members to a channel, and
creating and inspecting Keycloak accounts, and previewing or publishing test
digests without advancing scheduled coverage. Other commands remain available
through their existing interfaces; see [missing operations](missing.md).
Keycloak account inspection requires an identity plugin version that advertises
the `keycloak_inspect` capability; update both bundles to use it.

Do not run alongside the old monolith. Fresh installs only.
