# Chats API (T11)

`ChatService`: CreateChat, ListChats, GetChat, SendMessage, StreamChat, CancelTurn, built on the A2A tracker (T10).

## Behaviour

- **Ownership.** Every RPC loads the chat by (id, owner). Anyone else, a malformed id and an unknown id all get `NotFound`. The one exception is `CancelTurn`, which an administrator may call on any chat (never reading it).
- **Targets.** A chat starts with an optional target. In the first message of an unstarted chat a leading `@agent` (only at the very start; mid-text `@` is plain text) overrides it; the mention is stripped before the message is stored and sent. Unknown or hidden agents are `InvalidArgument`, agents that are not Ready `FailedPrecondition`. The first accepted message locks the target and sets the title (first message, about 60 characters, cut on a word boundary, no model involved). Afterwards an agent chat cannot change; a model chat may change model and MCP servers between turns but not kind. Chats that never received a message are not listed.
- **Sending.** `SendMessage` accepts text parts only (attachments are T13). It stores the user message, hands the turn to `Tracker.Send` with the caller's token and returns; the reply is written to `chat_events` and delivered by `StreamChat`. `request_id` makes it idempotent per chat (a repeat returns the original message, even after the turn ended). If the tracker refuses the turn (budget, sign-in, access), the stored message is removed again and the chat is left as it was, so the same request can be retried; the refusal is also in the event log. A chat with an open task (running, or waiting for an approval) refuses new messages with `FailedPrecondition`.
- **Pre-flight.** Before dispatch, `chats.WithConnections` checks the apps the target needs (an agent's user-mode servers, or a model chat's selected servers) through `credentials/preflight`. A missing or expired connection stores the message, appends a `NOT_CONNECTED` chat error (`app_id`, `server_id`, `connect_url`) and starts no task. A disabled store or a failed lookup never blocks.
- **Model chats** go to a `ModelChatSender` (`chats.WithModelChatSender`; T17's `generic` package). Without one they answer `Unimplemented` and change nothing. A sender that also implements `ModelTargetValidator` can refuse a model or MCP server when a target is chosen. The model and servers are stored on the thread and read at every send, so changing them between turns needs nothing else.
- **ListChats** groups by the caller's calendar (`time_zone`, IANA, default UTC): Today, Yesterday, This week (2 to 6 days back), Earlier. Newest first, keyset-paged on (last_activity, id); a group may continue on the next page, so clients merge groups with the same name. Filters: `model_chats`, or `agent_name`. `waiting_for_approval` is true while an approval with state PENDING exists for one of the chat's tasks (T18 creates them).
- **GetChat** reads chat, messages and events in one repeatable-read transaction; `last_event_id` is the cursor of that snapshot.
- **StreamChat** replays events after `after_event_id` (empty = all), then tails. One shared `LISTEN harness_chat_events` connection per process wakes the streams, which read their chat's events after their own cursor, so a lost or coalesced notification cannot drop an event (a reconnect wakes everyone, and the 20s heartbeat re-reads too). **Keepalive:** the server sends a `StreamChatResponse` without an event immediately when the stream opens (so it opens even when idle) and every 20 seconds while idle. Clients ignore responses with no `event`. Event ids are the cursor; they increase per chat.

## Wiring

`modules.All()` builds the a2a and catalog modules, then `chats.NewModule(a2aModule, catalogModule, opts...)` after them. Options:

- `chats.WithIdentity(func(ctx) (chats.Identity, error))`: T05 returns `Identity{UserID, IsAdmin, Token: func() (string, error)}` from its session (`auth.FromContext`, `auth.AccessToken`). Without it every RPC is `Unauthenticated`.
- `chats.WithHandlerOptions(connect.WithInterceptors(auth.Interceptor()))`.
- `chats.WithModelChatSender(x)` (T17: `generic.Generic`).

The module needs `HARNESS_DATABASE_URL` (it opens its own listener connection) and runs in api mode only.

## Limits worth knowing

- One open turn per chat is checked against tasks in the database plus the tracker's in-process guard; two replicas racing the same chat in the same instant could both pass the database check.
- Event ids come from a sequence and a chat's events are appended by one consumer at a time, so ids are in commit order in practice; a second writer (reconcile after a webhook) racing a live consumer could in theory commit out of order.
