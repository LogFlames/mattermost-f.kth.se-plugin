# Translator

Translates Mattermost posts into English with a configurable Mistral model:
automatically for posts in configured channels, and on request when someone
reacts with `:english:`.

## Requirements

- Mattermost 11.11 or later. SiteURL is used for post links in user notices.
- A Mistral API key.

Build with `make -C plugins/translator dist`, upload the bundle from `dist/` in
the System Console and enable the plugin. **Enable translation** defaults to
off; while it is off, the bot ignores posts and reactions.

## Features

- **Automatic translation.** New root posts (not replies) in a monitored
  channel are translated and delivered either as a thread reply in the channel
  (`reply`) or as a direct message from the bot to the author (`dm`), preceded
  by a configurable prefix message. Optionally, the author is also added to
  other channels.
- **Reaction translation.** Reacting with `:english:` to a post in a channel
  where `translator-bot` is a member appends a quoted translation, headed
  *Translation by @translator-bot*, to the original post. The bot adds its own
  `:english:` reaction to mark the post, so each post is translated once. If
  the post is edited or deleted while it is being translated, the translation
  is not added; the reacting user is told to react again, and the bot's marker
  is removed so they can.
- **Failure notices.** If a translation fails, the requesting user gets an
  ephemeral notice with a link to the post (as a thread reply for `reply`
  channels, otherwise in their direct message with the bot), and the error is
  reported.

## Configuration

### General

- **Error reporting channel**, **Audit channel** and **Audit level** (**None**
  or **Successful translations**). See [Reporting](#reporting).

### Translation

- **Enable translation**.
- **Monitored channels**: a list of entries, each with:

  | Field | Meaning |
  | --- | --- |
  | Name | Identifying name (required). |
  | Monitored channels | Channels to translate automatically (required; a channel may appear in only one entry). |
  | reply\|dm | `reply` (thread reply) or `dm` (direct message to the author). |
  | Add author to | Optional channels the post's author is added to. |
  | Mute auto-added channels | Initially mute these channels for authors newly added by this entry. Off by default; existing members' preferences are unchanged. |
  | DM prefix | Message sent before the translation; required for `dm`. |
  | Mistral model override | Optional model ID used instead of the default model for this entry. |

  Example: name `International`, monitored channel `~info`, delivery `dm`, DM
  prefix `Here is an English translation of your post in ~info:`.

  Add `translator-bot` to every monitored channel. Translation works without
  membership, but each such post is reported to the error channel.
- **Reaction translation excluded channels**: channels where `:english:` does
  not trigger a translation. Elsewhere, add `translator-bot` to a channel to
  enable reaction translation there.
- **System prompt prefix**, **User prompt prefix** and **Dictionary**: all
  three are required when a translation is requested. The dictionary (one
  `Swedish | English` pair per line) is appended to the system prompt, which
  should refer to it. The message is appended to the user prompt, or inserted
  where the user prompt contains `{message}`. Defaults are provided.

### Mistral

- **Mistral API key**.
- **Model and reasoning** (default `ministral-14b-2512`): the selector loads
  the chat models available to the saved key and shows context, capabilities
  and pricing when provided. Reasoning levels follow Mistral's documentation;
  Mistral Large 4 defaults to `low` and cannot disable reasoning. Save to apply
  changes.

Requests time out after 4 minutes; only the model's final answer is used.

## Reporting

- **Error reporting channel**: safe failure reports with identifiers (post,
  channel, user) and HTTP status where available; full errors stay in the
  server log. Restrict access to this channel.
- **Audit channel**: with **Successful translations**, each translation is
  recorded by post and channel ID, without the translated text.

The bot posts through the server API and needs no membership in these
channels. Set Mattermost's server log level to Debug for diagnostic messages.

## Privacy and limitations

- Posts selected for translation, including those in private channels, are
  sent to Mistral.
- Machine translations can be inaccurate.
- The plugin reuses an existing active `translator-bot` account, even one
  owned by a user or another plugin, without modifying it; otherwise it creates
  its own. Do not run it alongside another plugin that also translates with
  this bot.

See [IMPLEMENTATION.md](IMPLEMENTATION.md) for design and internals.
