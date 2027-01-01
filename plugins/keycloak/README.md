# Keycloak

Manages Keycloak accounts from Mattermost, migrates accounts between
Keycloak/SAML and Google Workspace/OpenID, and onboards international students
who sign in with SAML. Requires Mattermost 11.11 or later. Every feature is off
by default.

## Setup

1. Build with `make -C plugins/keycloak dist`, then upload and enable the
   bundle in **System Console → Plugins**.
2. In the plugin settings, enable the features you need (see below) and set
   **Client ID** and **Client secret** for a Keycloak client allowed to use the
   client-credentials grant and manage users in the `mattermost` realm.
3. Optionally choose an **Error reporting channel**, an **Audit channel** with
   **Audit level** set to record actions, and a **Moderation log channel**.
   Add the `f.kth.se-keycloak-bot` bot to each selected channel so it can post.

The Keycloak server address and realm are built into the plugin. Error posts
contain identifiers and HTTP status only; full errors stay in the server log.

## Permissions

All commands and dashboard actions require the **Manage system** permission
(system admins). Command autocomplete is shown only to system admins, but some
clients may still list the commands; execution is always permission-checked.

## Account management

Enable **Keycloak → Enable Keycloak management** to use these `/keycloak`
subcommands:

| Command | Effect |
|---|---|
| `/keycloak get @user` | Show, to you only, the user's Mattermost authentication and linked Keycloak profile with all attributes. |
| `/keycloak ban @user <reason>` | Ban the Keycloak account, record the reason, and deactivate the Mattermost account. |
| `/keycloak unban @user` | Unban the Keycloak account. Does not reactivate the Mattermost account. |
| `/keycloak reset-password @user` | Set a new temporary password that must be changed on first login. |
| `/keycloak new-user <email> <first-name> <last-name> <username> <yes\|no>` | Create a Keycloak account and show you a generated temporary password that must be changed on first login. Use `yes` for international accounts, which require **Allow international account creation**. |
| `/keycloak delete-user by-email <mattermost-email> [--also-deactivate]` | Permanently delete the Keycloak account whose `mattermostEmail` matches. |
| `/keycloak delete-user by-authdata @user [--also-deactivate]` | Same, matching the user's auth data against Keycloak's `mattermostID`. |
| `/keycloak set-login-method @user google\|saml` | Switch login method when both providers have an account for the same auth ID. |

Keycloak accounts are linked to Mattermost by the `mattermostID` attribute.
Changing the login method also enables Keycloak's Mattermost login permission
for SAML and disables it for Google/OpenID. Deleting a Keycloak account
without `--also-deactivate` leaves the Mattermost account active, but a user
still on SAML can no longer log in.

Ban and unban decisions, including the reason, are posted to the **Moderation
log channel** when one is selected; delivery failures are shown to the command
issuer and logged.

The [Admin dashboard](../admin-dashboard/README.md) can also create (domestic
accounts only), inspect, reset passwords for, ban, unban, delete, and set the
login method of Keycloak accounts when management is enabled, and run
`migrate-to-google` or `migrate-to-keycloak` when account migration is enabled.
Each action shows a preview first; generated passwords are shown once after applying. Its status
page reports configuration, feature switches, and whether credentials and
channels are configured.

## Account migration

Enable **Account migration → Enable account migration** and set **Google
service account JSON key** (with domain-wide delegation) and **Google
delegated administrator**.

- `/keycloak migrate-to-google list-org-units` lists org-unit keys.
- `/keycloak migrate-to-google create-kth @user <kth-id> <org-unit-key> [--keep-mamo-login-through-keycloak]`
  creates a Google account for a KTH user (`f-Ø` or `f-XX` keys).
- `/keycloak migrate-to-google create-external @user <name@fysiksektionen.se> <org-unit-key> [--force-mamo-login-through-google]`
  creates an external account (`alumner`, `external`, or `utility` keys).
- `/keycloak migrate-to-google bind @user <name@fysiksektionen.se> [--keep-mamo-login-through-keycloak]`
  binds an existing Google account.
- `/keycloak migrate-to-google unmigrate @user` restores the old Keycloak/SAML identity.
- `/keycloak migrate-to-keycloak prep|create|bind|update ...` migrates from
  Google/OpenID to Keycloak/SAML; run a subcommand without arguments for usage.

`create-kth` and `bind` switch login to Google/OpenID unless
`--keep-mamo-login-through-keycloak` is given; `create-external` keeps
Keycloak/SAML unless `--force-mamo-login-through-google` is given.
Deactivated accounts cannot be migrated or unmigrated; reactivate them first.
Google IDs already linked to a banned OpenID account are rejected.

The four **example DM/email** settings are message templates shown for the
migrated user. Placeholders: `{{username}}`, `{{account}}` (the full Google
address), `{{login_instructions}}`, and, for external accounts, `{{password}}`.
`{{login_instructions}}` describes the actual login path: external accounts use
the KTH button with their `@fysiksektionen.se` account, KTH accounts use the
KTH button directly, and accounts keeping SAML use their existing SAML login.
`{{login_method}}` is still accepted; templates with neither placeholder get
instructions appended. Review customized templates before sending.

## International-student onboarding

Enable **International student onboarding → Enable international student
onboarding** and configure **Default English teams**, **Default Swedish
teams**, **Default channels**, and **English channels (allowlist)**. Requires
**Client ID** and **Client secret**.

When a SAML user is created, the plugin checks Keycloak's
`isActuallyInternational` attribute. International users are added to the
configured teams and channels, recorded in **Tracked SAML users** (maintained
automatically), and have default public channels in the Swedish teams muted,
except allowlisted English channels. Muting and sidebar category placement
require the [Default channels](../default-channels/README.md) plugin with
category synchronization enabled.

Onboarding is not retried automatically. If Keycloak cannot be reached, the
user is left unchanged and the error channel reports the user ID. To recover,
re-run onboarding for that one user:

- **Admin dashboard → Re-run international onboarding**: enter the username,
  review the preview, then apply.
- `/force_sync_internationals @username`: available only when **Enable
  /force_sync_internationals** is also on.

A re-run repeats every step and is safe to repeat. It does nothing for users
Keycloak does not mark as international, fails without changes if Keycloak
cannot be reached, and rejects deactivated, bot, and non-SAML accounts.
Results, including partial failures, are audited and reported. Muting in a
newly joined Swedish team can fail until the user is in its default channels;
re-run later if muting is reported as failed.

Implementation notes: [IMPLEMENTATION.md](IMPLEMENTATION.md).
