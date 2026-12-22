# Migrating from the monolithic plugin

Temporary notes for moving from the older monolithic plugin and its
predecessors. These plugins target fresh installations: configuration, state,
queued jobs, bots, and URLs are not migrated.

- Do not run these plugins alongside the old monolith; they have overlapping
  commands, hooks, and scheduled jobs. Disable the old plugins first.
- Keycloak (`se.fysiksektionen.mattermost.keycloak`) replaces Identity, and
  General (`se.fysiksektionen.mattermost.general`) replaces Message Utilities.
  Transfer their settings manually, including OIDC default-team settings,
  which move to General onboarding.
- Old plugin-scoped jobs and bots are not transferred. Invite the new
  reporting bots to the configured channels.
- Coordinate updates to Keycloak, Default Channels, and Admin Dashboard; their
  plugin IDs have changed.
- Translator no longer reads its dictionary from a post. Copy the dictionary
  text into the **Dictionary** setting.
- The old website-publisher settings are not included.
