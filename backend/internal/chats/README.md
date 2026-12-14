# Chats API (T11)

`ChatService`: CreateChat, ListChats, GetChat, SendMessage, StreamChat, CancelTurn, RenameChat, ArchiveChat, UnarchiveChat, DeleteChat, RegenerateChatTitle, built on the A2A tracker (T10).

## Behaviour

- **Ownership.** Every RPC loads the chat by (id, owner). Anyone else, a malformed id and an unknown id all get `NotFound`. The one exception is `CancelTurn`, which an administrator may call on any chat (never reading it).
- **Targets.** A chat starts with an optional target. In the first message of an unstarted chat a leading `@agent` (only at the very start; mid-text `@` is plain text) overrides it; the mention is stripped before the message is stored and sent. Unknown or hidden agents are `InvalidArgument`, agents that are not Ready `FailedPrecondition`. The first accepted message locks the target and sets the title (first message, about 60 characters, cut on a word boundary, no model involved). Afterwards an agent chat cannot change; a model chat may change model and MCP servers between turns but not kind. Chats that never received a message are not listed.
- **Sending.** `SendMessage` accepts text parts only (attachments are T13). It stores the user message, hands the turn to `Tracker.Send` with the caller's token and returns; the reply is written to `chat_events` and delivered by `StreamChat`. `request_id` makes it idempotent per chat (a repeat returns the original message, even after the turn ended). If the tracker refuses the turn (budget, sign-in, access), the stored message is removed again and the chat is left as it was, so the same request can be retried; the refusal is also in the event log. A chat with an open task (running, or waiting for an approval) refuses new messages with `FailedPrecondition`.
- **Pre-flight.** Before dispatch, `chats.WithConnections` checks the apps the target needs (an agent's user-mode servers, or a model chat's selected servers) through `credentials/preflight`. A missing or expired connection stores the message, appends a `NOT_CONNECTED` chat error (`app_id`, `server_id`, `connect_url`) and starts no task. A disabled store or a failed lookup never blocks.
- **Model chats** go to a `ModelChatSender` (`chats.WithModelChatSender`; T17's `generic` package). Without one they answer `Unimplemented` and change nothing. A sender that also implements `ModelTargetValidator` can refuse a model or MCP server when a target is chosen. The model and servers are stored on the thread and read at every send, so changing them between turns needs nothing else.
- **ListChats** groups by the caller's calendar (`time_zone`, IANA, default UTC): Today, Yesterday, This week (2 to 6 days back), Earlier. Newest first, keyset-paged on (last_activity, id); a group may continue on the next page, so clients merge groups with the same name. Filters: `model_chats`, or `agent_name`; `archived=true` lists only archived chats (the default lists only active ones) and combines with the target filters. `waiting_for_approval` is true while an approval with state PENDING exists for one of the chat's tasks (T18 creates them).
- **History actions (issue #57).** RenameChat, ArchiveChat, UnarchiveChat, DeleteChat and RegenerateChatTitle are owner-only like every other lookup (someone else's chat, a malformed id and an unknown id are all NotFound). RenameChat trims the title, requires 1 to 200 characters and marks it manual (`threads.title_manual`, bumping `title_revision`) so automatic generation leaves it alone; it works on unstarted chats too, and the first message keeps a title that is already set. ArchiveChat sets `archived_at` (archiving twice keeps the first archive time) and hides the chat from the default list without deleting it; the chat stays readable and streamable by direct link, and an accepted SendMessage restores it to the active history. UnarchiveChat restores it explicitly. DeleteChat permanently removes the chat — messages, tasks, approvals and events cascade — and refuses with FailedPrecondition while a turn is open (cancel it first). The client confirms before calling it.
- **GetChat** reads chat, messages and events in one repeatable-read transaction; `last_event_id` is the cursor of that snapshot.
- **StreamChat** replays events after `after_event_id` (empty = all), then tails. One shared `LISTEN harness_chat_events` connection per process wakes the streams, which read their chat's events after their own cursor, so a lost or coalesced notification cannot drop an event (a reconnect wakes everyone, and the 20s heartbeat re-reads too). **Keepalive:** the server sends a `StreamChatResponse` without an event immediately when the stream opens (so it opens even when idle) and every 20 seconds while idle. Clients ignore responses with no `event`. Event ids are the cursor; they increase per chat.

## Wiring

`modules.All()` builds the a2a and catalog modules, then `chats.NewModule(a2aModule, catalogModule, opts...)` after them. Options:

- `chats.WithIdentity(func(ctx) (chats.Identity, error))`: T05 returns `Identity{UserID, IsAdmin, Token: func() (string, error)}` from its session (`auth.FromContext`, `auth.AccessToken`). Without it every RPC is `Unauthenticated`.
- `chats.WithHandlerOptions(connect.WithInterceptors(auth.Interceptor()))`.
- `chats.WithModelChatSender(x)` (T17: `generic.Generic`).
- `chats.WithTitles(func() chats.TitleRegenerator)` (issue #54's generator; see below).

The module needs `HARNESS_DATABASE_URL` (it opens its own listener connection) and runs in api mode only.

## Title regeneration (issue #54 integration)

`RegenerateChatTitle` is the history menu's explicit "regenerate title" request. This package does not generate titles — issue #54's generator does; there is exactly one title-generation system. The seam:

- `chats.TitleRegenerator` is `RegenerateTitle(ctx context.Context, owner, thread uuid.UUID) error`. The #54 generator (`Config.AutoTitles`) implements this exact signature.
- Wire it with `chats.WithTitles(func() chats.TitleRegenerator { return autoTitles })`. The function is read per request; without it (or when it returns nil) the RPC answers `Unimplemented` and changes nothing.
- The RPC checks ownership and that the chat has started (`target_locked`), calls `RegenerateTitle` and returns an ack. Generation is asynchronous: the new title appears in `ListChats` once written, and the client refreshes the history shortly after the ack. A `*connect.Error` from the generator passes through; any other failure becomes `Unavailable`.

Schema contract (migration `00013_chat_history_actions.sql`; apply it before #54's migration):

- `threads.title_manual boolean NOT NULL DEFAULT false` — set by `RenameOwnedThread` on every manual rename. Automatic generation must skip chats whose title is manual.
- `threads.title_revision bigint NOT NULL DEFAULT 0` — bumped by `RenameOwnedThread` on every rename. Guard the asynchronous generated write with the revision read at request time, so a rename that lands mid-generation is not overwritten.
- An accepted `RegenerateTitle` is an explicit user override of the manual-title protection: the generator must remember the request and, in the same UPDATE that writes the generated title, set `title_manual=false` and bump `title_revision`. The RPC itself never touches the title or the marker, so a failed generation leaves a manual title protected.
- `LockThreadTarget` (first accepted message) sets an empty title but never bumps the revision: it cannot race a regeneration, which requires an already-started chat.
- After combining both branches, renumber migrations if they collide (#57 owns 00013), then run `make generate db-generate` and commit the regenerated code.

## Limits worth knowing

- One open turn per chat is checked against tasks in the database plus the tracker's in-process guard; two replicas racing the same chat in the same instant could both pass the database check. DeleteChat's open-turn guard has the same race: a turn started in that instant would write into a deleted chat and fail.
- Event ids come from a sequence and a chat's events are appended by one consumer at a time, so ids are in commit order in practice; a second writer (reconcile after a webhook) racing a live consumer could in theory commit out of order.
