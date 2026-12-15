# Dagblad

Dagblad publishes daily and weekly summaries in Swedish and English. It uses
Mistral to judge whether each item is current and to write a concise summary;
the plugin supplies the layout and links to Mattermost posts. It does not
change users' notification settings.

## Installation and configuration

Build with `make -C plugins/digest dist`, upload the bundle from `dist/` in
Mattermost's System Console, and enable the plugin. The digest feature itself
defaults to off.

In the plugin's settings configure (settings are grouped as Digest, Schedule and
destinations, Prompts, Mistral, Error reporting and audit, and Advanced timing):

- Separate lists of **public** source channels for Swedish and English recent
  posts. Each list feeds only digests in its language. Private channels, direct
  messages, and group messages are not allowed as recent-post sources. A
  language needs at least one source channel when one of its destinations is
  configured.
- A separate **private** current-information channel. Restrict its membership
  to administrators who may curate material for the digest.
- Up to four destination channels: daily Swedish, daily English, weekly Swedish,
  and weekly English. Leave any channel empty to disable that scheduled post.
  Configured destinations must be distinct from each other, the sources and
  the current-information channel.
- The daily publication time and weekly publication day and time. Times use
  24-hour `HH:MM` format; defaults are daily at 17:23 and weekly on Monday at
  12:15. Both use `Europe/Stockholm` time.
- Optionally enable **Send empty daily digests** and **Send empty weekly
  digests** independently. Both default to off.
- Optionally, under **Advanced timing**, the generation lead time (5 minutes),
  missed-slot grace period (60 minutes), initial look-back (24 hours daily, 7
  days weekly) and maximum catch-up age (48 hours daily, 14 days weekly). The
  initial look-back may not exceed the maximum catch-up age. The maximum prompt
  size per Mistral batch (40000 bytes) is under **Mistral**.
- A Mistral API key, chat model, optional reasoning level, and the system and
  user prompts. A dictionary (defaulting to the chapter's Swedish | English
  glossary; clear it to omit) is appended to every language's
  generation request to provide specialized vocabulary context. The saved
  API key is used to load the model selector. Prompt changes apply after
  saving; the plugin's response contract and formatting remain enforced
  separately. Existing saved prompts may need to be updated to use the default
  relevance guidance.
- Optionally, an error-reporting channel and an audit channel. Set the audit
  level to **Published digests** to enable publication audit messages.

Ensure Mattermost's SiteURL is configured. The plugin reads and posts through
the server API; its bots do not need channel membership or permissions for
these operations. `f.kth.se-dagblad-bot` (Fysiksektionens Dagblad) posts
Swedish digests and item feedback, `f.kth.se-dagblad-en-bot` (Physics Chapter
News) posts English digests, and `f.kth.se-digest-bot` reports errors and audit
events. Digests do not send special mentions.

## Schedule and content

The daily digest runs every day at its configured time and the weekly digest
runs on its configured day and time, in `Europe/Stockholm` time. Generation
starts shortly before the scheduled publication (five minutes by default); prepared
digests are held until their scheduled time. Each cadence has its own checkpoint.
The first run considers the previous 24 hours or seven days, respectively.
Catch-up is limited to 48 hours for daily and 14 days for weekly (defaults); older missed
coverage is reported rather than silently presented as complete. A slot missed
by more than the configured grace period (default 60 minutes; downtime or re-enabling) is skipped with a report
instead of being published late; its posts remain covered by the next digest.

System admins can use the admin dashboard's **Test digest** action to select a
configured cadence and language, preview the last 24 hours (daily) or 7 days (weekly), and optionally
publish the reviewed result to its configured channel, marked as a test. The
preview also lists every candidate Mistral excluded as outdated or irrelevant,
including its source content and verdict. Curated items are selected normally,
and their feedback replies may be updated. Test runs do not advance either
cadence's checkpoint; the same posts may appear again in the scheduled digest.
Previews expire after five minutes. If publication has an uncertain or partial
outcome, check the destination before trying again.

The admin dashboard's **Clear digest coverage** action resets both cadence
checkpoints for all teams so the next digests reconsider posts from the previous
24 hours (daily) and seven days (weekly), published at the next scheduled slot
rather than immediately. It does not require a team selection.
It refuses to run while either cadence has a pending publication, and it does
not clear pending or possibly partial work.

Recent root posts and replies containing an actual `@channel` mention are
considered. A new qualifying reply can bring an older root back into the
digest; the root and recent qualifying replies are supplied together for
context. Ordinary replies do not trigger inclusion. The digest links to the
root and to new qualifying updates. Each thread is one digest item.

Mistral receives candidates in bounded batches and judges whether recent posts
are relevant to a wider chapter audience and whether items are current.
Individual requests aimed at a few people are normally excluded; events and
other broadly useful announcements are included. When relevance is unclear,
the default prompt favors inclusion. Curated current-information items are
not filtered for relevance. Each language is generated separately from its configured recent-post sources;
the shared curated current-information items are considered in both. Mistral
returns a verdict for each candidate and a short introduction in that
generation's language. Source content is usually already in the target
language, so Mistral is instructed not to translate it unnecessarily and to
translate only details needed from other-language messages. The dictionary is
appended, with a short usage heading, to every language's system prompt. It is instructed
to use at most two short sentences, prioritizing what is happening and useful
details such as the date, time, place, or deadline; readers can follow the link
for more. If neither
language is configured for a cadence, that cadence does not run and pending
work remains paused. If a destination is cleared while a run is pending,
unposted parts for that destination are skipped after reconciling their status.
Items classified outdated or irrelevant are omitted; items of uncertain
currentness are included. Invalid responses and unavailable required context
fail the run rather than being treated as successful. Invalid responses
are retried once for the affected batch, which can incur an additional Mistral
request. After a scheduled generation attempt fails, the plugin waits for the
next scheduled run before trying again, retaining the previous coverage
checkpoint. A restart during generation also defers that attempt until the next
run. An empty digest is posted as a short notice only if the corresponding
daily or weekly option is enabled. Each language is evaluated separately, and
the test digest preview follows the same option. Responses containing a single JSON code
fence are accepted and validated in the same way as unfenced JSON. Relevance and currentness decisions
and summaries are fallible, so review the results and do not rely on them as a
guarantee that all relevant information is included or remains accurate.

Mistral also assigns each included recent post to one category (studies,
events, industry, recruiting, reminders, or miscellaneous) and ranks the posts
within each category by context-aware relevance rather than alphabetically.
Industry includes company events and all company or business recruiting and
opportunities, such as internships; recruiting covers non-industry recruiting,
including chapter positions and committees. Empty
categories are omitted. A reminder whose original post is already included in
the same batch is dropped; reminders are covered only within a batch.

Example (the links are illustrative):

> ### Dagbladet · 2026-12-07
> *Den här informationen är sammanfattad av AI och kan vara felaktig eller inaktuell.*
>
> #### Utskick
>
> ##### Evenemang
>
> - **[Dags för vårmöte](https://example.org/post)** — Skicka in dina idéer
>   före fredag. Läs inlägget för mer information.
>
> #### Aktuell information
>
> - **[Anmälan till banketten är öppen](https://example.org/post)** — Det
>   finns fortfarande tid att anmäla sig.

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

## Curating current information

Create one root post per item in the private current-information channel. Start
with one or more date lines, each in `DD-MM-YYYY` or `YYYY-MM-DD` form,
optionally followed by `daily`, `weekly`, or `both`. Omitting the cadence means
`both`. Follow the date lines with a title and text:

```text
2026-12-07 daily
2026-12-10 weekly

Exam registration
Registration closes on 10 December; check the course page for details.
```

Alternatively, put a local Mattermost team post permalink after the date lines
and optionally add editorial context on the following lines:

```text
10-12-2026 both

https://mattermost.example.org/team/pl/abcdefghijklmnopqrstuvwxyz
Emphasize the registration deadline.
```

Use the actual Mattermost SiteURL, team and post ID. A link to a post in the
private current-information channel is allowed and published, but readers
without access to that channel cannot open it; the error channel is notified
when such an item is used. Items whose linked post is deleted or missing are
skipped. Text-only items have no invented link.

For daily digests, a date matches that publication date. For weekly digests,
it matches the Monday–Sunday week containing the Monday publication date.
Multiple matching dates still produce one item. Dates determine when an item
is considered; Mistral still decides whether it is current. Edit or delete
the root post to update or remove an item. The bot posts or updates a reply
with its interpretation and scheduling information; malformed items are
skipped until corrected.

## Privacy and operation

Selected language-specific source text, qualifying replies, linked content and
editorial context are sent to Mistral. Administrators are responsible for ensuring that curated
text and any linked content are appropriate for the destination audience and
for external processing. An eligible linked post can be private; its content
may therefore be summarized in the destination even if its link is inaccessible
to some readers. Do not put credentials in any source or curated content.

Disabling the feature pauses queued work. Before publication the plugin
rechecks source visibility, source revisions, configuration and
age. Deleted sources are omitted when an unpublished run is regenerated on
the next worker cycle. Unpublished invalidated runs are reconciled and
regenerated; a partially published run is preserved and reported for
administrator review rather than silently treated as complete or duplicated.
Check the error channel and server
logs for failures. An unresolved partial run blocks that cadence and requires
operator intervention; do not blindly clear its state or repost its parts.
Scheduled publication attempts whose outcomes cannot be reconciled are also
held for review rather than retried, to avoid duplicate posts.
