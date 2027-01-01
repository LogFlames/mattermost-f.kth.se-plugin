# Föhseriet implementation

## Emoji protection

Protected emoji and replacement emoji use the shared emoji selector, with custom
search/previews and support for typed standard or not-yet-created names. The
multi-value protected selection and single replacement still save `:name:`
strings, so enforcement behavior is unchanged.

- `MessageWillBePosted` and `MessageWillBeUpdated` replace protected `:name:`
  occurrences in the message text with a `strings.Replacer`. Edits that do not
  change the message text are not re-filtered. Authorization uses the post
  author's user ID.
- The channel is looked up only when a replacement would change the message.
  If the lookup fails, the post is rejected rather than allowed unfiltered.
- `ReactionHasBeenAdded` removes protected reactions after they are added; if
  the post or channel cannot be loaded, the reaction is left and an error is
  reported.
- Rules are validated in `OnConfigurationChange` only while protection is
  enabled, so disabled rules can be saved in an intermediate state.

## Online status

A single worker (`internal/worker`) refreshes statuses every 30 seconds and
immediately on configuration changes. Each user is re-checked against the
current configuration before the update, so removals take effect mid-cycle.
A status update that fails or does not return `online` is reported.

## Reporting

`internal/reporting` posts errors with safe identifiers and keeps full errors
in the server log. Audit delivery failures are reported to the error channel;
error delivery failures are logged.

## Dashboard status

`GET /admin/status` (system admins) reports configuration validity, both
feature switches, the emoji rule count and scope, the Föhsare count (warning
when status refresh is on without users) and the reporting channels. The
plugin keeps no durable work, so there are no queue counts.

## Code layout

All server code is in `server/main.go`; shared emoji-name parsing is in
`internal/emoji`.
