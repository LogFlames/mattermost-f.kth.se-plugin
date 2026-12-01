# Translator

Translates configured channel posts and posts marked with the `english` reaction
using Mistral. Requires Mattermost 11.11 or later.

Install webapp dependencies, build with `make -C plugins/translator dist`, then
upload and enable the bundle. Configure the Mistral API key, model, prompts,
dictionary and monitored channels in the System Console. The bot account
`translator-bot` must belong to a channel for reaction-triggered translations;
configured automatic translations do not require membership. Optional error and
audit channels must permit the bot to post.

This plugin owns its bot and does not adopt a bot owned by another plugin. Do not
run it alongside an older monolithic plugin with translation enabled. Fresh
installs are supported; configuration and bot migration are not provided.

Other plugins can reuse the Go client and authorized model-list handler in
`internal/mistral`, and bind the shared webapp model setting to their own plugin ID.
