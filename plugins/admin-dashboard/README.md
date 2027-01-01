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
dashboard. Actions are grouped by plugin, starting with General when it has
available actions. Disabled actions and actions from stopped, missing, or
incompatible plugins are hidden, along with any empty categories.

## Actions

| Action | Owner plugin and required setting | Same as |
|---|---|---|
| Sync categories | Default channels: **Enable category synchronization** | `/force_sync_categories` |
| Set / Unset default channel | Default channels: **Enable default channels** | `/default_channel set\|unset` |
| Add team members | General: **Enable mass add** | `/mass_add` |
| Switch Town Square | General: **Enable Town Square switch** | — |
| Change team URL | General: **Enable team URL rename** | — |
| Search posts | General: **Enable regex post search** | — |
| Re-run international onboarding | Keycloak: **Enable international student onboarding** | `/force_sync_internationals @user` |
| Create Keycloak account | Keycloak: **Enable Keycloak management** | `/keycloak new-user` (domestic only) |
| Inspect Keycloak account | Keycloak: **Enable Keycloak management** | `/keycloak get` |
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
- Other administration, such as Keycloak bans and migrations, Google Groups,
  and `/member` commands, remains in the owner plugins' commands and settings.

Implementation notes: [IMPLEMENTATION.md](IMPLEMENTATION.md).
