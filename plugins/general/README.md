# General

Provides default-team onboarding, text-emoticon preservation, moderator
reminders, `@reactions` expansion, team and member commands, `/mass_add` and
team leave cleanup. Requires Mattermost 11.11 or later.

Install webapp dependencies, build with `make -C plugins/general dist`,
then upload and enable the bundle. Configure each feature in the System Console.
Moderator reminders use this plugin's `f.kth.se-general-bot`; invite it
where needed. `@reactions` is
represented by the `reactions` bot. The plugin reuses an existing active bot
with that username, including one owned by a user or another plugin; otherwise
it creates its own.

Onboarding is disabled by default and no authentication methods are selected.
Enable it and select methods and teams to add newly created non-bot users to
the teams in the configured order. Supported Mattermost authentication services
are email/password, LDAP, SAML, OpenID Connect, GitLab, Google and Office 365.
Selections match the stored Mattermost service, not an upstream provider
behind OpenID or SAML. Existing users are not backfilled. General onboarding
and Keycloak's international-student SAML onboarding run independently if both
are enabled and applicable.

Failures are queued before team changes and retried after 30 seconds for the
first three attempts, then hourly. Each failed attempt is logged and reported
to the configured error channel, subject to duplicate-report rate limiting.
Jobs expire 24 hours after account creation, even while disabled. Pending jobs
pause while onboarding is disabled; retries use current team settings and
discard expired jobs or users who are deleted or no longer match a selected
authentication method. Partially completed memberships are retained.

Reaction channel joins are disabled by default. Enable them and add a rule for
each post ID, selecting one or more emoji names in `:name:` format and
destination channels. Repeat the post ID to map different
reactions to different channels.
Anyone able to react to that post can gain access to the selected channels,
including private channels, so choose the post and destinations carefully.
Only new reactions are processed; removing a reaction does not remove channel
membership. Channel joins are subject to Mattermost's membership constraints.
Failures are reported through the configured error channel and server log;
successful joins can be recorded in the audit channel.

Team and member commands are disabled by default. When enabled, `/team join|leave|list`
and `/member add|remove` (team admins) are available. `/mass_add` and the admin
dashboard's **Add team members** action are enabled separately under **Channel
membership**; they add current team members to the channel without removing anyone.
Team leave cleanup applies Mattermost's per-channel client cleanup after
server-initiated team leaves, as described in the
[root README](../../README.md#team-leave-cleanup-workaround). These actions can
be recorded in the audit channel.

The two **Interface fixes** are independently disabled by default. Profile
popover wrapping removes the non-heading `white-space: nowrap` declaration.
The System Console layout fix removes the targeted console overflow and wrapper
height declarations, while retaining other applicable CSS rules. These
compatibility fixes run in the web and desktop webapps, not native mobile
apps. They depend on Mattermost's internal CSS selectors; verify profile text,
System Console layout and scrolling after enabling them and after upgrades.
Clients update when settings change or their connection is restored. Disable
the corresponding setting to restore the original declarations.
If the generated Mattermost CSS was previously edited directly, restore the
original assets before using these switches; the plugin cannot restore a
declaration already missing from the served stylesheet.

Thread locking, `/at-channel` and `@channel` limits are managed by the
[Moderation plugin](../moderation/README.md).
