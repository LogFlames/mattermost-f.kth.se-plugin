# Users who leave synced channels

Channel syncs are add-only: an eligible Google Group member who leaves can be
added again on a later sync. Two possible policies are:

1. **Respect leaving.** Record a voluntary departure as a per-user,
   per-channel opt-out and exclude that user from later sync additions. Provide
   a way to rejoin and clear the opt-out. Decide how to handle overlapping
   syncs, admin removals, sync restarts, and concurrent leaves and additions.
2. **Enforce membership and explain it.** Keep adding eligible users, but
   explain the sync and identify its creator so users can ask for help. This
   avoids opt-out state, but users cannot leave permanently while eligible.

The plugin implements option 2. After the initial sync, every successful
channel addition by a scheduled sync or `/google group sync now` gets a DM
from the Google Groups bot, including first-time additions and re-additions.
The initial channel sync and one-off channel additions do not send these
messages. The message is configurable in **Teams and channels** and must
contain `{{channel}}` and `{{creator}}`; these are replaced with a channel link
and the sync creator's mention. `{{group}}` is replaced with the Google Group
address; if omitted, the address is appended. An empty setting uses the default.

Team syncs follow the same policy: subsequent scheduled additions receive a
bot DM, but the initial sync and one-off team additions do not. Configure the
team message separately with `{{team}}` and `{{creator}}`; `{{group}}` is
optional and is appended when omitted. If a paired team and channel sync adds
a user to both, the user receives both messages.

No departure history is stored. If a DM fails, the plugin reports an
operational error; it does not undo the addition or retry the DM. If multiple
syncs target the same channel, the sync that actually adds the user supplies
the creator in the message.
