# Admin dashboard implementation

Provides a central, system-admin-only interface at
`/plug/se.fysiksektionen.mattermost.admin-dashboard/admin` for previewing and
running actions supplied by the Default channels, General, Keycloak, Google
Groups, and Dagblad plugins, and for a read-only status overview of every F
plugin.
Requires Mattermost 11.11 or later.

Owner plugins serve `/plugins/<owner-id>/admin`; preview/apply actions use the
shared `internal/dashboard` handler, which checks `PermissionManageSystem`, builds a
deterministic preview, stores it briefly, rebuilds it on execute and compares
fingerprints, then audits and reports the result. The dashboard imports owner
manifests to address their plugin IDs and checks each owner's advertised
capabilities before showing any of its actions. Only nonempty owner categories
are rendered, all collapsed initially, and the Status page is selected by
default. No bot or credentials are owned by this dashboard.

The URL fragment selects the page: `#status` or the action `id` with
underscores replaced by hyphens. Navigation pushes a history entry, and
`hashchange`/`popstate` select the linked action and expand its category.
Fragments for unavailable actions are replaced with `#status`; fragment changes
while a request is running are reverted because leaving would discard it.

## Status page

The dashboard reads plugin states with `Client4.getPluginStatuses()` and, for
each running F plugin, `GET /plugins/<id>/admin/status`, which returns
`{version: 1, items: [{label, value, level, detail}]}` with `level` one of
`ok`, `info`, `off`, `warning`, or `error`. Owners serve it through
`dashboard.Handler.Status` or `dashboard.ServeStatus`, record configuration
loads with `dashboard.ConfigState`, and keep reports cheap, local (no external
service calls), bounded, and free of credentials and message contents. A 404
means the plugin reports no status.

## Action parameters and secrets

Action descriptors in `admin_page.jsx` list generic `params` (text, email,
date, select, checkbox, textarea; optional `showIf`, owner-provided choices
from options or a read-only route). Only visible, non-empty params are sent,
and `params` is omitted for actions without any. Owners validate every key.
Apply results may contain `secrets: [{label, value}]`; the shared handler
returns them only to the requester and strips them from audit posts and
server logs, and the dashboard shows them once.

Currently available actions are category sync, per-user international-student
onboarding re-runs, setting and unsetting default channels, adding team
members to a channel, switching Town Square, changing team URL names,
searching posts by regular expression, creating and inspecting Keycloak
accounts, resetting Keycloak passwords, banning and unbanning, changing login
methods, migrating between Google and Keycloak, deleting Keycloak accounts,
backfilling reaction channels and default channels, one-off Google group additions, scheduling
Google Groups team removals, and previewing or publishing test digests without
advancing scheduled coverage. Post search, like Keycloak inspection, calls a read-only
owner route instead of the preview flow. The `name` input is sent only to
actions that use it, because older owners reject unknown fields.
Dagblad serves its own digest endpoints rather than the shared preview flow. Other commands remain available
through their existing interfaces.
Keycloak account inspection requires a Keycloak plugin version that advertises
the `keycloak_inspect` capability; update both bundles to use it.

Do not run alongside the old monolith. Fresh installs only.

## Operations outside the dashboard

- Keycloak organizational-unit listing (outside the migration form) remains a
  slash command.
- Google Group membership management, syncs, and usergroup management remain
  in Google Groups commands and settings.
- `/member add` and `/member remove` manage individual team members.
  `/team join`, `/team leave`, and `/team list` remain self-service.
