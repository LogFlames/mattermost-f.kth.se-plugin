# Translator

Translates configured channel posts and posts marked with the `english` reaction
using Mistral. Requires Mattermost 11.11 or later.

Install webapp dependencies, build with `make -C plugins/translator dist`, then
upload and enable the bundle. Configure the Mistral API key, model, prompts,
dictionary and monitored channels in the System Console. The bot account
`translator-bot` must belong to a channel for reaction-triggered translations;
configured automatic translations do not require membership. Optional error and
audit channels must permit the bot to post.

The plugin reuses an existing active `translator-bot`, including one owned by a
user or another plugin; otherwise it creates its own. Plugin-owned bot profiles
are synchronized on activation. Externally owned bots are not modified; ask
their owner to reactivate them if necessary. Do not run this
plugin alongside an older monolithic plugin with translation enabled. Fresh
installs are supported; configuration migration is not provided.

Other plugins can reuse the Go client and authorized model-list handler in
`internal/mistral`, and bind the shared webapp model setting to their own plugin ID.
