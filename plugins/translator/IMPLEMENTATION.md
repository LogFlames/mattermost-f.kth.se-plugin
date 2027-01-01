# Translator implementation

Administrator-facing behavior and configuration are in the
[README](README.md). This file records design decisions and internals.

## Code layout

- `server/main.go`: configuration, bot setup, hooks and the model-list
  endpoint (`/mistral/models`).
- `server/translator.go`: channel configuration validation, automatic and
  reaction translation, delivery, notices, audit and error reporting.
- `server/admin_status.go`: the admin dashboard status report.
- `webapp/src/components/translator_channels.jsx`: the **Monitored channels**
  table, built with the shared matrix setting factory. Its validation mirrors
  `validateTranslatorConfiguration` on the server.

The Mistral client, model list handler and model setting control are shared in
`internal/mistral` and the root webapp so other plugins can bind them to their
own plugin ID.

## Design decisions

- **No durable state.** Translations run synchronously in the post and
  reaction hooks; nothing is queued, so disabling the feature simply stops
  handling new events. In-flight work rechecks the switch after Mistral
  responds and before each delivered message.
- **Reaction marker.** The bot's own `:english:` reaction marks a post as
  handled, so concurrent or repeated reactions do not translate it twice. The
  marker is removed again whenever translation does not complete, allowing a
  retry.
- **Edit/delete race.** Reaction translations re-read the post after Mistral
  responds. If it was deleted or its `EditAt` or message changed, the post is
  left unchanged and the reacting user gets an ephemeral notice instead of
  overwriting the newer content.
- **Membership.** Reaction translation requires channel membership so that
  administrators opt channels in by adding the bot. Automatic translation does
  not, but reports non-membership because translating in a channel the bot is
  not visibly part of would surprise members. For auto-add muting, the plugin
  checks membership before adding because Mattermost also returns success for
  existing members. It updates only the new member's mute preference.
- **Dictionary in configuration.** The dictionary is a setting rather than a
  post the bot reads, so it is versioned with the configuration and needs no
  channel access.
- **Bot reuse.** `translator-bot` is obtained with `bot.EnsureAllowExisting`:
  an existing active bot is reused regardless of owner and only a
  plugin-owned bot gets its profile image set. Ask an external owner to
  reactivate the bot if needed.

## Mistral requests

The system message is the system prompt, a newline and the dictionary. The
user message replaces `{message}` in the user prompt, or appends the message
when the placeholder is absent. A per-entry model override replaces the model
ID and uses that model's default reasoning. The shared client allows 4 minutes
per request and returns only final-answer text. The model list is served with
the saved API key so it works while other settings are invalid.

## Failure handling

Errors go through `reporting.Reporter.Error`: the full error is logged, and the
error channel receives the operation plus safe identifiers and HTTP status;
identical reports are rate-limited to one per minute. If the pre-add membership
check fails, the auto-add is still attempted without muting. A mute update
failure is reported without undoing the add or interrupting translation.
Translation failures also notify the requesting user without quoting the post.
Audits record only post and channel IDs.

## Dashboard status

`server/admin_status.go` serves `GET /admin/status` (system admins):
configuration validity, the feature switch, whether the Mistral API key and
model are set (warning while enabled), configured and excluded channel counts,
and the reporting channels. Translations run in hooks without durable queues,
so there is no pending work to count.
