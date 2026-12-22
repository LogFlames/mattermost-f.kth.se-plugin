# Föhseriet

Reserves selected custom emoji for the Föhsare and can keep their accounts
shown as online. Both features are off by default.

## Requirements

Mattermost 11.11 or later. Build and upload the bundle as described in the
[repository README](../../README.md#build-and-deploy). Keeping users online
requires Mattermost user statuses to be enabled.

## Features

### Protected emoji

When someone other than a Föhsare posts or edits a message containing a
protected emoji (`:name:`), it is replaced according to its rule before the
message is saved. A protected emoji reaction by anyone else is removed.

- Applies in the selected teams, or every team with **Protect emoji in all
  teams**. Direct and group messages are only covered when **Include direct and
  group messages** is on.
- Existing messages and reactions are not scanned.
- If the plugin cannot determine a message's team, the message is rejected
  with a request to try again, and an error is reported.

### Online status

With **Keep Föhsare online**, the selected users are set online immediately and
every 30 seconds, overriding away, do not disturb, and offline. Removing a user
or disabling the feature stops the refreshes but does not restore their
previous status.

## Configuration

**General**

- **Föhsare**: users allowed to use the protected emoji and whose status can be
  kept online.
- **Error reporting channel**, **Audit channel**: optional; add
  `@f.kth.se-fohseriet-bot` to them so it can post.
- **Audit level**: **None** (default) or **Emoji replacements**, which records
  replaced messages and removed reactions by user, channel, and post ID.

**Protected emoji**

- **Protect selected emoji**: enables the feature.
- **Emoji rules**: each rule maps one or more protected emoji to one
  replacement, all in `:name:` format. The default maps `:fohserietserdig:` to
  `:eyes:`. An emoji may be protected by only one rule, and a replacement may
  not itself be protected; invalid rules prevent saving while the feature is
  enabled. An empty list protects nothing.
- **Protect emoji in all teams**, **Teams**: scope. With the all-teams option
  off, an empty team selection protects no teams.
- **Include direct and group messages**: also protect DMs and group messages.

**Online status**

- **Keep Föhsare online**: enables the status refresh.

## Reporting

Errors are posted to the error channel with identifiers only; full details are
in the server log. Audit entries for replacements are written before the
message is committed, so they do not guarantee that it was saved. Reports never
include message contents.

See [IMPLEMENTATION.md](IMPLEMENTATION.md) for internals.
