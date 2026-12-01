# Agent guidance

- Plugins are independently deployable and own their configuration, state,
  bots, and feature operations. Keep the admin dashboard webapp-only; its
  feature owners authorize and execute actions.
- Share reusable worker mechanics and Mistral code, but keep schedules and
  feature-specific behavior independent. Reuse shared frontend libraries and
  factories rather than duplicating controls.
- Identity's default-channel and category features depend on team/channels.
  Preserve their versioned inter-plugin contract, explicit failure handling,
  and durable, idempotent retries.
- Plugin and feature switches default to off. Disabled durable work must not
  execute; respect feature-specific expiry and authorization rules on resume.
- Provide error reporting and, where applicable, audit logging through the
  owning plugin. Never include credentials in channel posts; distinguish
  partial or unknown outcomes from success.
- Target fresh installations unless asked otherwise. Do not add legacy bot
  adoption, state migration, or URL compatibility by default.
- If work reveals a durable, non-obvious convention or outdated guidance,
  update AGENTS.md or the appropriate documentation when in scope; otherwise
  report a concise suggested update. Avoid recording transient task details.