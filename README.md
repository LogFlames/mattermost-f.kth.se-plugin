# Fysiksektionen Mattermost plugins

Independently deployable Mattermost plugins used by Fysiksektionen. Install
only the plugins you need; each is configured in its own System Console page
and all features are off by default.

| Plugin | Purpose |
|---|---|
| [Admin dashboard](plugins/admin-dashboard/README.md) | Review and run bulk actions provided by installed feature plugins |
| [Bot settings](plugins/bot-settings/README.md) | Admin Console configuration exposed to existing external bots |
| [Dagsblad](plugins/digest/README.md) | Scheduled bilingual digests of public posts and current information |
| [Default channels](plugins/default-channels/README.md) | Default channels and sidebar category synchronization |
| [Föhseriet](plugins/fohseriet/README.md) | Föhsare emoji protection and online status |
| [General](plugins/general/README.md) | Team onboarding, reaction channel joins, and message utilities |
| [Google Groups](plugins/google-groups/README.md) | Manage Google Groups and sync them with channels |
| [Keycloak](plugins/keycloak/README.md) | Keycloak accounts, Google migration, international onboarding |
| [Moderation](plugins/moderation/README.md) | Thread locking and channel-wide mention limits |
| [Notifications](plugins/notifications/README.md) | Notification defaults and channel notification policies |
| [Statistics](plugins/statistics/README.md) | Message statistics page |
| [Translator](plugins/translator/README.md) | Mistral-based message translation |

Most plugins require Mattermost 11.11 or later; see each plugin's README.
Implementation notes live in each plugin's `IMPLEMENTATION.md`.

## Repository layout

- `plugins/<name>/` — one plugin each: Go server, webapp, `plugin.json`.
- `internal/` — Go packages shared by the plugin servers.
- `webapp/` — the single npm workspace: dependencies, build and test tooling,
  and shared admin-console controls ([details](webapp/README.md)).
- `templates/starter-plugin/` — [template](templates/starter-plugin/README.md)
  for new plugins (not built or deployed).
- [`AGENTS.md`](AGENTS.md) — conventions for contributors and coding agents.

## Build and deploy

Use the Node.js version in `.nvmrc` and the Go version in `go.mod`.

```sh
npm ci --prefix webapp
make dist                       # all plugins
make -C plugins/<name> dist     # one plugin
make test-ci && make check-style
```

Upload `plugins/<name>/dist/*.tar.gz` in **System Console → Plugins**, keeping
the packaged `webapp/dist` files together. To deploy with `./deploy.sh <name|all>`, copy
`set_secret.sh.example` to `set_secret.sh` and set the SSH host and admin
credentials; use the HTTPS URL directly, as HTTP redirects break API requests.
For a local Docker server, fill in `set_secret.local.sh` from its example and
run `./deploy.sh --local <name|all>`; never put production credentials there.
