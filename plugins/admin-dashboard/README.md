# Admin dashboard

One System Console page where system admins preview and run bulk actions
provided by other plugins. Requires Mattermost 11.11 or later. The dashboard
has no settings, bot, or credentials of its own: each action is authorized,
applied, audited, and reported by the plugin that owns it.

## Setup

1. Build with `make -C plugins/admin-dashboard dist`, then upload and enable
   the bundle in **System Console → Plugins**.
2. Install and enable the owner plugins for the actions you want, and turn on
   the setting listed below in each owner's settings.
3. Open **Admin dashboard** from this plugin's System Console page.

Only users with the **Manage system** permission (system admins) can use the
dashboard. It opens on the **Status** page. Actions are grouped by plugin in
collapsible categories, which start collapsed. Disabled actions and actions
from stopped, missing, or incompatible plugins are hidden, along with any
empty categories.

The address bar tracks the open page, so you can bookmark or share a link to
it: add `#status` or an action's name in lowercase with hyphens, for example
`/plug/se.fysiksektionen.mattermost.admin-dashboard/admin#keycloak-reset-password`.
Links to unavailable actions open the Status page.

## Status

A read-only overview of every F plugin: whether it is installed and running,
its version, whether its saved settings are valid, its feature switches,
whether credentials and reporting channels are configured, and pending or
scheduled work such as queued jobs, digest runs, and team removals. Problems
that need attention are marked **Warning** or **Error**. Credentials and
message contents are never shown.

## Actions

| Action | Owner plugin and required setting | Same as |
|---|---|---|
| Sync categories | Default channels: **Enable category synchronization** | `/force_sync_categories` |
| Set / Unset default channel | Default channels: **Enable default channels** | `/default_channel set\|unset` |
| Add team members | General: **Enable mass add** | `/mass_add` |
| Switch Town Square | General: **Enable Town Square switch** | — |
| Change team URL | General: **Enable team URL rename** | — |
| Search posts | General: **Enable regex post search** | — |
| Backfill reaction channels | General: **Enable reaction channel joins** | — |
| Add members to defaults | Default channels: **Enable default channels** | — |
| Add group members | Google Groups: **Enable team and channel group operations** | `/google group add`, `/google group team add` |
| Remove from team | Google Groups: **Enable team and channel group operations** | `/google group team remove` |
| Re-run international onboarding | Keycloak: **Enable international student onboarding** | `/force_sync_internationals @user` |
| Create Keycloak account | Keycloak: **Enable Keycloak management** | `/keycloak new-user` (domestic only) |
| Inspect Keycloak account | Keycloak: **Enable Keycloak management** | `/keycloak get` |
| Reset Keycloak password | Keycloak: **Enable Keycloak management** | `/keycloak reset-password` |
| Ban / Unban Keycloak account | Keycloak: **Enable Keycloak management** | `/keycloak ban\|unban` |
| Change login method | Keycloak: **Enable Keycloak management** | `/keycloak set-login-method` |
| Delete Keycloak account | Keycloak: **Enable Keycloak management** | `/keycloak delete-user` |
| Migrate to Google | Keycloak: **Enable account migration** | `/keycloak migrate-to-google` |
| Migrate to Keycloak | Keycloak: **Enable account migration** | `/keycloak migrate-to-keycloak` |
| Test digest / Clear digest coverage | Dagblad: **Enable digests** | — |

## Using an action

Choose an action and its scope (team, channel, or username), then **Generate
preview**. Review the listed changes, tick the confirmation, and **Apply
reviewed changes**. Previews expire after five minutes, and state is checked again
before applying; if it changed, apply is rejected and you must preview again. Results distinguish
completed, queued, and failed changes, and partial failures are reported in
the owner plugin's error channel.

Example: to repair onboarding for an international student, choose **Re-run
international onboarding**, enter `@student`, review the team, channel,
tracking, category, and muting steps, then apply. Users not marked
international in Keycloak are left unchanged.

Notes:

- **Create Keycloak account** asks for the temporary password only after the
  preview and creates domestic accounts only.
- **Inspect Keycloak account** uses **Inspect account** and shows details
  without creating a preview.
- **Test digest** shows a private preview or, after review, publishes to the
  configured channel. It uses Mistral tokens, can take a few minutes, and does
  not advance scheduled coverage. **Clear digest coverage** asks for explicit
  confirmation.
- **Reset Keycloak password** and both migration actions' create modes show
  the generated password once after applying. It is not stored, audited, or
  logged; copy it before leaving the page.
- **Remove from team** saves a removal job, which the Google Groups removal
  worker runs on the chosen date (or as soon as possible) and re-evaluates.
  View or cancel it in the Google Groups settings.
- Other administration, such as Google Group syncs and `/member` commands,
  remains in the owner plugins' commands and settings.

Implementation notes: [IMPLEMENTATION.md](IMPLEMENTATION.md).
