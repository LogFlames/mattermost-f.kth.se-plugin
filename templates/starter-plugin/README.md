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

Replace the placeholders in `plugin.json`, `Makefile`, the webpack config, and
the server bot details. Keep and adapt `IMPLEMENTATION.md`; add a concise,
user-oriented `README.md` for the plugin.

Add the plugin to `PLUGINS` in the root `Makefile`, the `plugins` array in
`deploy.sh` (keep dependency order), the `extracted-plugins` matrix in
`.github/workflows/build.yml`, and the plugin list in the root `README.md`.
Run `npm ci --prefix webapp` once, then `make -C plugins/<name> dist`.

See [IMPLEMENTATION.md](IMPLEMENTATION.md) for framework and contribution
conventions.
