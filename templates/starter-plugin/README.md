# Starter plugin template

An empty plugin skeleton to copy when starting a new plugin. It lives outside
`plugins/` and is not compiled, tested, linted, bundled, deployed, or checked
by CI. Go and webpack files carry a `.tmpl` suffix so `go test ./...` ignores
them; the copy steps below remove the suffix.

## Creating a plugin

Pick a directory name (`<name>`, e.g. `my-feature`) and a plugin ID
(`se.fysiksektionen.mattermost.<name>`), then from the repository root:

```sh
cp -R templates/starter-plugin plugins/<name>
rm plugins/<name>/README.md
mv plugins/<name>/server/main.go.tmpl plugins/<name>/server/main.go
mv plugins/<name>/webpack.config.js.tmpl webapp/webpack.<name>.config.js
```

Then replace the placeholders:

- `plugins/<name>/plugin.json`: `id`, `name`, `description`, and the settings
  header.
- `plugins/<name>/Makefile`: `PLUGIN_ID` and `PLUGIN_NAME` (must equal `<name>`).
- `webapp/webpack.<name>.config.js`: replace `starter` in both paths and set
  `uniqueName` to the plugin ID so its lazy chunks cannot collide with others.
- `plugins/<name>/server/main.go`: the bot username, display name
  and description.
- Add the plugin to `PLUGINS` in the root `Makefile`, the `plugins` array in
  `deploy.sh` (keep dependency order), the `extracted-plugins` matrix in
  `.github/workflows/build.yml`, and the plugin list in the root `README.md`.
  Add a `README.md` for the plugin.

Run `npm ci --prefix webapp` once, then `make -C plugins/<name> dist`.

## Framework conventions

- **Independence.** A plugin owns its configuration, state, bots, commands, and
  schedules. Do not import another plugin's code; share only through
  `internal/` packages or a versioned, explicitly failing inter-plugin
  contract. See [AGENTS.md](../../AGENTS.md).
- **Settings.** Declare settings in `plugin.json` under
  `settings_schema`. Each key maps to an exported field of the server
  `configuration` struct, loaded with `API.LoadPluginConfiguration` in
  `OnConfigurationChange`. Feature switches default to `false`, and disabled
  features must do nothing, including resumed durable work. Mattermost controls
  whether the plugin itself is enabled. Deep-copy
  slices before storing the configuration.
- **Custom settings (`"type": "custom"`).** Register a React component per key in
  `webapp/src/index.js` with `registry.registerAdminConsoleCustomSetting`. Reuse
  the shared controls instead of writing new ones:
  - `webapp/src/shared/components/admin_settings/selectors.js`: ready-made
    channel, team, and user selectors (`SelectChannel`, `SelectChannels`,
    `SelectUsers`, ...).
  - `select_setting_factory.jsx`: a setting holding one selector.
  - `matrix_setting_factory.jsx`: a table of named fields (see
    `matrix_setting_factory.md`), including `sort` and `maxHeight` options.
- **Bots.** Create bots with `internal/bot` (`bot.Ensure`; `EnsureAllowExisting`
  to reuse an existing bot).
- **Reporting.** Report failures through `Reporter.Error`, which logs the full
  detail and posts only the operation name to the error channel. Use
  `reporting.Audit` for audit posts and `reporting.Debug` for debug logs. Never
  include credentials or message contents in logs or channel posts, and
  distinguish partial or unknown outcomes from success.
- **Background work.** Use `internal/worker` for goroutine groups and waiting
  rather than ad hoc goroutines.
- **Admin dashboard.** The dashboard is webapp-only; a feature plugin exposes
  authorized HTTP actions (see `internal/dashboard`) and the owner executes
  them.
- **Tests.** Add a Go test for behavior in `server/` and a Jest test beside
  `webapp/src/index.js` (the included `index.test.js` verifies setting
  registration). Test authorization, side effects, and safety rather than exact
  prose. CI runs both for every plugin in its matrix.

Mattermost 11.11 or later is required (`min_server_version`).
