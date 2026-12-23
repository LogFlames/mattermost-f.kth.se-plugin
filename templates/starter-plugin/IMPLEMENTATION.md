# Starter plugin implementation notes

## Framework conventions

- **Independence.** A plugin owns its configuration, state, bots, commands, and
  schedules. Do not import another plugin's code; share only through
  `internal/` packages or a versioned, explicitly failing inter-plugin
  contract. See [AGENTS.md](../../AGENTS.md).
- **Settings.** Declare settings in `plugin.json` under `settings_schema`.
  Each key maps to an exported field of the server `configuration` struct,
  loaded with `API.LoadPluginConfiguration` in `OnConfigurationChange`.
  Feature switches default to `false`, and disabled features must do nothing,
  including resumed durable work. Mattermost controls whether the plugin
  itself is enabled. Keep general reporting settings in their own section,
  separate from feature settings. Deep-copy slices before storing the
  configuration.
- **Custom settings (`"type": "custom"`).** Register feature setting
  components in `webapp/src/index.js` with `registerSettings` from
  `webapp/src/shared/register_settings`. Register the shared error and audit
  channel selectors with `registerReportingSettings`; use a key prefix when
  the configuration fields have one. Reuse shared controls instead of writing
  new ones:
  - `webapp/src/shared/components/admin_settings/selectors.js`: ready-made
    channel, team, and user selectors (`SelectChannel`, `SelectChannels`,
    `SelectUsers`, ...).
  - `select_setting_factory.jsx`: a setting holding one selector.
  - `matrix_setting_factory.jsx`: a table of named fields (see
    `matrix_setting_factory.md`), including `sort` and `maxHeight` options.
- **Bots.** Create bots with `internal/bot` (`bot.Ensure`; use
  `EnsureAllowExisting` only to reuse an existing bot).
- **Reporting.** Report failures through `Reporter.Error`, which logs full
  diagnostics and posts only safe, actionable context to the error channel.
  Use `reporting.Audit` for audit posts and `reporting.Debug` for structured
  debug logs. Never include credentials or message contents in logs or channel
  posts, and distinguish partial or unknown outcomes from success. Where audit
  levels apply, include a disabled option and only levels for meaningful
  operations.
- **Background work.** Use `internal/worker` for goroutine groups and waiting
  rather than ad hoc goroutines. For durable KV workers, batch progress
  checkpoints in bounded pages where retry semantics allow; persist
  recovery-critical intents before side effects. Avoid rewriting the full job
  once per processed item. If processing may delete keys during an
  offset-paginated KV scan, first collect matching keys with
  `internal/kvutil.ListKeys`.
- **Deployment.** Assume a single-node Mattermost deployment. Process-local
  locks are valid for that deployment but do not coordinate across instances;
  replace them with distributed coordination before supporting a cluster.
- **Admin dashboard.** The dashboard is webapp-only; a feature plugin exposes
  authorized HTTP actions (see `internal/dashboard`) and the owner executes
  them.
- **Tests.** Add a Go test for behavior in `server/` and a Jest test beside
  `webapp/src/index.js` (the included `index.test.js` verifies setting
  registration). Test authorization, side effects, and safety rather than
  exact prose. CI runs both for every plugin in its matrix.

Mattermost 11.11 or later is required (`min_server_version`).
