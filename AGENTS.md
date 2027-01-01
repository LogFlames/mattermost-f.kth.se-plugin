# Agent guidance

- Plugins are independently deployable and own their configuration, state,
  bots, and feature operations. Keep the admin dashboard webapp-only; its
  feature owners authorize and execute actions.
- Every server plugin serves the dashboard's read-only `/admin/status` through
  `internal/dashboard` and records configuration loads with
  `dashboard.ConfigState`. Keep status local, bounded, and free of credentials.
  Return generated credentials from dashboard actions only under the `secrets`
  result key, which the shared handler strips from audits and logs.
- Share reusable worker mechanics and Mistral code, but keep schedules and
  feature-specific behavior independent. Reuse shared frontend libraries and
  factories rather than duplicating controls.
- When deduplicating code, rename the shared files, tests, and symbols to
  reflect their shared purpose rather than retaining a feature-specific name.
- When a feature spans many related files, prefer a dedicated,
  idiomatically named subpackage where feasible. Refer to owned components by
  their specific names rather than masking them with generic local aliases.
- Follow surrounding plugin manifest conventions: group general reporting
  settings separately from feature settings, and register shared channel
  selectors for reporting channels instead of requiring raw IDs.
- Feature switches default to off; Mattermost controls whether a plugin is
  enabled. Disabled durable work must not execute; respect feature-specific
  expiry and authorization rules on resume.
- Mattermost calls `OnConfigurationChange` before `OnActivate`; configuration
  errors are logged without stopping the plugin, but `OnActivate` errors prevent
  activation and the settings UI from loading. Keep plugins activatable for
  configuration repair, report invalid settings, and fail closed for affected
  operations until valid settings are loaded; do not re-run strict configuration
  validation in `OnActivate`.
- For durable KV workers, batch progress checkpoints in bounded pages where
  retry semantics allow; persist recovery-critical intents before side effects.
  Avoid rewriting the full job once per processed item.
- When processing may delete keys during an offset-paginated KV scan, first
  collect the matching keys with `internal/kvutil.ListKeys`; do not mutate the
  store while scanning it.
- Assume a single-node Mattermost deployment. Process-local locks are valid for
  that deployment but do not coordinate across instances; replace them with
  distributed coordination before supporting a cluster.
- For user-facing output, prefer testing required data and behavior over exact
  prose or formatting. Keep assertions for authorization, side effects, and
  safety; do not reduce meaningful output checks to merely non-empty strings.
- Mattermost rewrites Slack-style `<target|text>` links in slash-command
  responses before Markdown rendering, even inside code spans and across
  lines. Write placeholders in Mattermost-facing text as uppercase names
  (`GROUP_EMAIL`, `@USERNAME`, `ID`) rather than `<name>`.
- Provide error reporting and, where applicable, audit logging through the
  owning plugin. Never include credentials in channel posts; distinguish
  partial or unknown outcomes from success.
- Where audit levels are applicable, include a disabled option and only levels
  for meaningful operations.
- Error-channel reports should include actionable, safe context by default,
  such as the affected configuration entry, identifiers, and HTTP status.
  Keep full diagnostics in the server log; never post raw API errors or
  message contents to the channel.
- Use `internal/reporting.Debug` for structured server debug logs; configure
  Mattermost's server log level to see them. Report failures with
  `reporting.Reporter.Error` instead, and never log credentials or post contents.
- Target fresh installations unless asked otherwise. Do not add legacy bot
  adoption, state migration, or URL compatibility by default.
- Keep each plugin `README.md` concise and user-oriented: features, setup, and
  important technical constraints. Put implementation details in that
  plugin's `IMPLEMENTATION.md` instead of lengthening the README.
- If work reveals a durable, non-obvious convention or outdated guidance,
  update AGENTS.md or the appropriate documentation when in scope; otherwise
  report a concise suggested update. Avoid recording transient task details.
- Before finishing, check that CI passes; if it fails for changes in scope, fix it.