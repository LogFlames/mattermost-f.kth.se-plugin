# Dagblad

Publishes daily and weekly Mattermost digests in Swedish and English. Mistral
selects and summarizes recent announcements and curated current information;
each digest item links readers to the original post.

## Requirements

- Mattermost 11.11 or later, with **SiteURL** configured (digest links and
  curated post links depend on it).
- A Mistral API key.
- Optionally, the [Admin dashboard](../admin-dashboard/README.md) plugin for
  test digests and coverage resets.

Build with `make -C plugins/digest dist`, upload the bundle from `dist/` in the
System Console and enable the plugin. **Enable digests** defaults to off.

## Features

- **Scheduled digests.** Up to four posts: daily Swedish, daily English, weekly
  Swedish and weekly English, each published at its configured time in
  `Europe/Stockholm` time. Digests do not send special mentions and do not
  change anyone's notification settings.
- **Recent posts.** Root posts and replies containing an actual `@channel`
  mention in the configured public source channels are considered. A new
  `@channel` reply brings its thread back into the digest; ordinary replies do
  not. Each thread is one item, linking to the root and the new updates.
- **Relevance filtering and categories.** Mistral drops items that are outdated
  or only aimed at a few people, keeps items whose relevance or currentness is
  unclear, sorts recent posts into categories (studies, events, industry,
  recruiting, reminders, miscellaneous) and ranks them by relevance. Each
  summary is at most two short sentences.
- **Curated current information** from a private channel, see
  [Curating current information](#curating-current-information).
- **Empty digests** are posted as a short notice only when enabled for that
  cadence; otherwise nothing is posted.
- **Admin dashboard actions** (system admins, feature enabled):
  - **Test digest** previews a configured cadence and language over the initial
    look-back window, including every candidate Mistral excluded and why, and
    can publish the reviewed result to its destination marked as a test.
    Previews expire after five minutes. Test runs do not affect scheduled
    coverage, so the same posts may appear again in the next digest; curated
    items' feedback replies may be updated.
  - **Clear digest coverage** resets daily and weekly coverage so that the next
    scheduled digests look back over the initial look-back window. It refuses
    to run while a digest is pending publication.
- **Admin dashboard status** shows configuration validity, the next scheduled
  digests and any pending or blocked run.

Example output (links are illustrative):

> ### Daily brief · 2026-12-07
> *This information is AI-summarized and may be incorrect or outdated.*
>
> #### Recent posts
>
> ##### Events
>
> - **[Time for the spring meeting](https://example.org/post)** — Send in your
>   ideas by Friday. Read the post for details.
>
> #### Current information
>
> - **[Banquet registration is open](https://example.org/post)** — There is
>   still time to sign up.

The Swedish digest (*Dagbladet*) uses the same layout with Swedish headings.

## Configuration

Settings are in the System Console under the plugin's settings.

### Digest

- **Enable digests**.
- **Public Swedish source channels** and **Public English source channels**:
  public channels whose recent posts feed only that language's digests. A
  language needs at least one source when one of its destinations is set.
- **Private current-information channel**: an active private channel. Restrict
  membership to administrators allowed to curate digest content.

### Schedule and destinations

- **Daily Swedish channel**, **Daily English channel**, **Weekly Swedish
  channel**, **Weekly English channel**: leave empty to disable that post. A
  cadence with no destinations does not run. Destinations must be active team
  channels, distinct from each other, the sources and the current-information
  channel.
- **Daily digest time** (default `17:23`), **Weekly digest day** (default
  Monday) and **Weekly digest time** (default `12:15`), as 24-hour `HH:MM`.
- **Send empty daily digests** (default off) and **Send empty weekly digests**
  (default on), evaluated separately for each language.

### Prompts

**Digest system prompt**, **Digest user prompt** and **Dictionary** (an
optional glossary, one `Swedish | English` pair per line, appended to every
language's system prompt; clear it to omit). Defaults are provided. The
required response format and the digest layout are enforced by the plugin
regardless of the prompts. Review saved prompts after upgrading, since saved
values are not replaced by new defaults.

### Mistral

**Mistral API key**, **Model and reasoning** (the selector loads models with
the saved key; default `mistral-large-4`), and **Maximum prompt size (bytes)**
(default 40000; candidates are sent in batches of at most this size).

### Advanced timing

| Setting | Default | Meaning |
| --- | --- | --- |
| Generation lead time (minutes) | 5 | Generation starts this long before the slot; the digest is posted at the slot. |
| Missed slot grace period (minutes) | 60 | A slot that cannot be published within this time (downtime, re-enabling) is skipped and reported; its posts remain for the next digest. |
| Daily initial look-back (hours) | 24 | Window for test digests and after a coverage reset. |
| Daily maximum catch-up (hours) | 48 | Older posts are never included, even after downtime; older uncovered time is reported. |
| Weekly initial look-back (days) | 7 | As above, weekly. |
| Weekly maximum catch-up (days) | 14 | As above, weekly. |

An initial look-back may not exceed its maximum catch-up age.

### Bots

The plugin creates `f.kth.se-dagblad-bot` (*Fysiksektionens Dagblad*, Swedish
digests and curated-item feedback), `f.kth.se-dagblad-en-bot` (*Physics Chapter
News*, English digests) and `f.kth.se-digest-bot` (error and audit reports).
They read and post through the server API and do not need channel membership.

## Curating current information

Post one root post per item in the current-information channel. Start with one
or more date lines (`DD-MM-YYYY` or `YYYY-MM-DD`), each optionally followed by
`daily`, `weekly` or `both` (the default), then a title line and text:

```text
2026-12-07 daily
2026-12-10 weekly

Exam registration
Registration closes on 10 December; check the course page for details.
```

Alternatively, follow the date lines with a permalink to a post on this
Mattermost site (`<SiteURL>/<team>/pl/<post-id>`) and optional editorial
context:

```text
10-12-2026 both

https://mattermost.example.org/team/pl/abcdefghijklmnopqrstuvwxyz
Emphasize the registration deadline.
```

- A daily digest uses items dated on its publication date; a weekly digest uses
  items dated in the Monday–Sunday week containing its publication date.
  Mistral still decides whether the item is current.
- Shortly after an item is posted or edited, the Swedish bot replies with its
  interpretation and schedule or, for malformed items, the problem; malformed items are skipped until corrected.
  Edit or delete the root post to update or remove an item.
- Items linking to deleted or missing posts are skipped. Text-only items have
  no link. Linked posts in private channels (including the current-information
  channel) are summarized and linked, but readers without access cannot open
  the link; linking to the current-information channel is reported to the
  error channel.

## Reporting

Under **Error reporting and audit**:

- **Error reporting channel**: safe failure reports with identifiers and
  configuration context; full errors stay in the server log. Restrict access
  to this channel.
- **Audit channel** and **Audit level** (**None** or **Published digests**):
  records scheduled and test digest publications.

Set Mattermost's server log level to Debug for diagnostic messages.

## Privacy and limitations

- Selected source text, qualifying replies, linked post content and editorial
  context are sent to Mistral. Only configure sources and curate content you
  may share with the destination audience and an external processor, and never
  include credentials.
- Selection, categorization and summaries are AI-generated and fallible; they
  do not guarantee that all relevant information is included or accurate.
- The first scheduled digest after enabling waits for the next slot and covers
  posts from when the feature was enabled. Disabling the feature pauses pending
  work; on resume, slots older than the grace period are skipped.
- A failed generation is retried at the next scheduled slot, with coverage
  continuing from the last published digest (within the maximum catch-up age).
- Before publishing, the plugin rechecks the configuration and source posts and
  regenerates the digest if they changed. A digest that was already partly
  posted is not regenerated or reposted: it blocks that cadence and is reported
  for administrator review. Check the destination channels and server log, and
  do not repost parts or clear plugin state blindly.
- If a test publication reports an uncertain or partial outcome, check the
  destination before retrying.

See [IMPLEMENTATION.md](IMPLEMENTATION.md) for design and internals.
