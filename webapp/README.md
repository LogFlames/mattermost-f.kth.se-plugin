# Shared webapp workspace

The single npm workspace for all plugin frontends: one lockfile, build/test
tooling, and shared admin-console controls in `src/shared/`. Plugin sources
live in `plugins/<name>/webapp/src`; each plugin builds its own independent
bundle and on-demand chunks (`webpack.<name>.config.js`).
`plugins/package.json` defines the frontend package boundary for linting;
dependencies are installed only here.

- `npm run lint`, `npm run check-types`, `npm run test-ci` — checks.
- `npm run test:plugin-bundles` — after building keycloak, general, moderation,
  digest and bot-settings, serves their archives under a Mattermost subpath and loads their
  settings together to test packaged chunk loading.

Webpack tree-shakes the TypeScript source shipped with `mattermost-redux`
rather than its CommonJS output.
