# Chats API (T11)

`ChatService`: CreateChat, ListChats, GetChat, SendMessage, StreamChat, CancelTurn, RenameChat, ArchiveChat, UnarchiveChat, DeleteChat, RegenerateChatTitle, built on the A2A tracker (T10).

## Behaviour

- **Ownership.** Every RPC loads the chat by (id, owner). Anyone else, a malformed id and an unknown id all get `NotFound`. The one exception is `CancelTurn`, which an administrator may call on any chat (never reading it).
- **Targets.** A chat starts with an optional target. In the first message of an unstarted chat a leading `@agent` (only at the very start; mid-text `@` is plain text) overrides it; the mention is stripped before the message is stored and sent. Unknown or hidden agents are `InvalidArgument`, agents that are not Ready `FailedPrecondition`. The first accepted message locks the target. Afterwards an agent chat cannot change; a model chat may change model and MCP servers between turns but not kind. Chats that never received a message are not listed.
- **Titles.** The first message supplies a fallback (about 60 characters or an attachment name). With `HARNESS_TITLE_MODEL` and `HARNESS_GATEWAY_LLM_URL` configured, the API attempts a background summary of the opening text. See [operations](../../../docs/operations.md#35-model-chats-the-generic-agent). Use `RenameOwnedThread` for manual edits, including same-value edits, so `title_revision` always advances. `Config.AutoTitles.RegenerateTitle(ctx, owner, thread)` accepts explicit regeneration and reads the first user text. The model result is discarded if the title or revision changed. Title changes never alter activity ordering.
- **Sending.** `SendMessage` accepts text parts only (attachments are T13). It stores the user message, hands the turn to `Tracker.Send` with the caller's token and returns; the reply is written to `chat_events` and delivered by `StreamChat`. `request_id` makes it idempotent per chat (a repeat returns the original message, even after the turn ended). If the tracker refuses the turn (budget, sign-in, access), the stored message is removed again and the chat is left as it was, so the same request can be retried; the refusal is also in the event log. A chat with an open task (running, or waiting for an approval) refuses new messages with `FailedPrecondition`.
- **Pre-flight.** Before dispatch, `chats.WithConnections` checks the apps the target needs (an agent's user-mode servers, or a model chat's selected servers) through `credentials/preflight`. A missing or expired connection stores the message, appends a `NOT_CONNECTED` chat error (`app_id`, `server_id`, `connect_url`) and starts no task. A disabled store or a failed lookup never blocks.
- **Model chats** go to a `ModelChatSender` (`chats.WithModelChatSender`; T17's `generic` package). Without one they answer `Unimplemented` and change nothing. A sender that also implements `ModelTargetValidator` can refuse a model or MCP server when a target is chosen. The model and servers are stored on the thread and read at every send, so changing them between turns needs nothing else.
- **ListChats** groups by the caller's calendar (`time_zone`, IANA, default UTC): Today, Yesterday, This week (2 to 6 days back), Earlier. Newest first, keyset-paged on (last_activity, id); a group may continue on the next page, so clients merge groups with the same name. Filters: `model_chats`, or `agent_name`; `archived=true` lists only archived chats (the default lists only active ones) and combines with the target filters. `waiting_for_approval` is true while an approval with state PENDING exists for one of the chat's tasks (T18 creates them).
- **History actions (issue #57).** RenameChat, ArchiveChat, UnarchiveChat, DeleteChat and RegenerateChatTitle are owner-only like every other lookup (someone else's chat, a malformed id and an unknown id are all NotFound). RenameChat trims the title, requires 1 to 200 characters and marks it manual (`threads.title_manual`, bumping `title_revision`) so automatic generation leaves it alone; it works on unstarted chats too, and the first message keeps a title that is already set. ArchiveChat sets `archived_at` (archiving twice keeps the first archive time) and hides the chat from the default list without deleting it; the chat stays readable and streamable by direct link, and an accepted SendMessage restores it to the active history. UnarchiveChat restores it explicitly. DeleteChat permanently removes the chat — messages, tasks, approvals and events cascade — and refuses with FailedPrecondition while a turn is open (cancel it first). The client confirms before calling it.
- **GetChat** reads chat, messages and events in one repeatable-read transaction; `last_event_id` is the cursor of that snapshot.
- **StreamChat** replays events after `after_event_id` (empty = all), then tails. One shared `LISTEN harness_chat_events` connection per process wakes the streams, which read their chat's events after their own cursor, so a lost or coalesced notification cannot drop an event (a reconnect wakes everyone, and the 20s heartbeat re-reads too). The stream sends the current title on open and after changes, independently of the event cursor. Empty responses every 20 seconds while idle are keepalives.

## Wiring

`modules.All()` builds the a2a and catalog modules, then `chats.NewModule(a2aModule, catalogModule, opts...)` after them. Options:

- `chats.WithIdentity(func(ctx) (chats.Identity, error))`: T05 returns `Identity{UserID, IsAdmin, Token: func() (string, error)}` from its session (`auth.FromContext`, `auth.AccessToken`). Without it every RPC is `Unauthenticated`.
- `chats.WithHandlerOptions(connect.WithInterceptors(auth.Interceptor()))`.
- `chats.WithModelChatSender(x)` (T17: `generic.Generic`).
- `chats.WithTitles(func() chats.TitleRegenerator)` optionally overrides the configured generator for explicit history actions.

The module needs `HARNESS_DATABASE_URL` (it opens its own listener connection) and runs in api mode only.

## Title regeneration

`RegenerateChatTitle` checks ownership and that the chat has started. It returns `Unimplemented` without a configured generator. Otherwise the RPC acknowledges the background request, and the result appears in `ListChats` and `StreamChat` once written.

Automatic generation skips manual titles. Explicit regeneration may replace one, but only the successful conditional update clears `title_manual` and increments `title_revision`. Failures preserve the manual title and a later rename always wins. Migration `00013` supplies both fields; `00014` notifies open streams without recording titles in the transcript.

## Limits worth knowing

- One open turn per chat is checked against tasks in the database plus the tracker's in-process guard; two replicas racing the same chat in the same instant could both pass the database check. DeleteChat's open-turn guard has the same race: a turn started in that instant would write into a deleted chat and fail.
- Event ids come from a sequence and a chat's events are appended by one consumer at a time, so ids are in commit order in practice; a second writer (reconcile after a webhook) racing a live consumer could in theory commit out of order.
