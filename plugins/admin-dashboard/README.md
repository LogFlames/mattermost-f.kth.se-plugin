# Admin dashboard

Provides a central, system-admin-only interface at
`/plug/se.fysiksektionen.mattermost.admin-dashboard/admin` for previewing and
running actions supplied by the teams/channels and identity plugins.
Requires Mattermost 11.11 or later.

Install webapp dependencies, build with `make -C plugins/admin-dashboard dist`,
then upload and enable the bundle. Each action requires its corresponding
feature plugin; unavailable or incompatible plugins are reported in the UI.
Enable the dashboard and the desired owner features in their plugin settings.
The feature plugin authorizes and executes every action and stores its own
short-lived previews. No bot or credentials are owned by this dashboard.

Do not run alongside the old monolith. Fresh installs only.
