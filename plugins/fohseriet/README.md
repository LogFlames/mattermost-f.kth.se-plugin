# Föhseriet

Build with `make -C plugins/fohseriet dist`, install the bundle on Mattermost
11.11 or later, and enable the plugin. Select the Föhsare in the System
Console. The two features are independently disabled by default.

Configure emoji rules using names in `:name:` format. Each rule maps one or
more protected emoji to a replacement. The default maps `:fohserietserdig:`
to `:eyes:`; an empty rule list protects no emoji. An emoji may appear as a
protected emoji only once. A replacement cannot itself be protected.

When emoji protection is enabled, unauthorized uses of selected emoji in new
or edited messages are replaced according to their rules; unauthorized reactions
are removed. Enable **Protect emoji in all teams** to apply the rules to every
team, or leave it off and select the affected teams. An empty team selection
protects no teams when the all-teams option is off. Direct and group messages
are excluded by default; enable **Include
direct and group messages** to protect them regardless of the team selection. The message author's
identity determines authorization. Existing messages and reactions are not
scanned. If the team cannot be determined, affected message submissions are
rejected and reaction removal is skipped; errors are reported.

When online status is enabled, the plugin sets selected users online immediately
and every 30 seconds, including when they select away, do not disturb, or
offline. Removing a user or disabling the feature stops future refreshes but
does not restore their previous status. Mattermost user statuses must be enabled.

Configure optional error and audit channels and ensure
`@f.kth.se-fohseriet-bot` can post there. The audit level is either None or
Emoji replacements; the latter also reports removed reactions. Message
replacement reports describe a requested replacement before the message is
committed, so they do not guarantee that the message was saved. Reports do not
include message contents. Audit and error delivery failures are logged.
