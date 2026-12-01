# Message statistics

Shows message counts and character totals for selected users, teams, channels,
or threads. Mattermost 11.11 or later is required.

Build with `make -C plugins/statistics dist` from the repository root, then
upload and enable the resulting bundle in Mattermost. The webapp uses the
dependencies installed in the root `webapp` directory.

Signed-in users can open
`/plug/se.fysiksektionen.mattermost.statistics/stats`. Reports return
aggregates, not message text; totals can include private channels and DMs.
The plugin must be enabled in its settings. The `f.kth.se-statistics-bot`
reports operational errors to the optional configured channel.
