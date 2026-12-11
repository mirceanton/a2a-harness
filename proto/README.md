# Harness v1 contract

Connect service names below omit the `harness.v1` package. All lists use opaque
page tokens. The server enforces ownership and authorization, including on streams
and shared snapshots. `GetChat.last_event_id` is the snapshot cursor;
`StreamChat.after_event_id` is exclusive. Persist events independently of the
browser connection and replay before tailing. Model and MCP settings may change
between turns, but the model-vs-agent target and chosen agent lock on first send.
Only the owner may approve or reject; an owner or administrator may cancel a
turn or run. `TaskState` follows A2A v1.0; automation runs use SUBMITTED for
queued and WORKING for running. A2A context IDs remain server-side. The backend
must authorize chat IDs and never trust exposed task IDs as authorization.
Artifact text updates append when `append` is true and replace when false;
`last_chunk` can accompany a full replacement.

## Screen mapping

Every desktop shell with a sidebar also uses `ChatService.ListChats`,
`InboxService.ListApprovals`, and `ProfileService.GetProfile`. Picker screens use
`AgentService.ListModels`, `ListAgents`, and `ListMcpServers`.

| Screenshot | RPCs beyond the shared shell |
| --- | --- |
| Main.png | ChatService.CreateChat, SendMessage; picker |
| Chat.png | ChatService.GetChat, SendMessage, StreamChat, CancelTurn; picker |
| Threads.png | ChatService.GetChat, SendMessage, StreamChat, CancelTurn; InboxService.Approve, Reject; picker |
| Inbox.png | InboxService.ListApprovals, ListRuns, Approve; ChatService.GetChat |
| Automations.png | AutomationService.ListAutomations, GetAutomation, CreateAutomation, UpdateAutomation, DeleteAutomation, PauseAutomation, RotateWebhookSecret, TestAutomation, ListAutomationRuns; AgentService.ListAgents |
| Agents.png | AgentService.ListAgents, GetAgentChange; ChatService.CreateChat |
| NewAgent.png | AgentService.ListModels, ListMcpServers, ListCredentialReferences, PreviewAgentChange, OpenAgentChange |
| NewTeam.png | AgentService.ListModels, ListAgents, PreviewAgentChange, OpenAgentChange |
| Profile.png | ProfileService.GetProfile, GetUsage |
| ProfileSettings.png | ProfileService.GetSettings, UpdateSettings, TestNotification; AgentService.ListModels |
| ProfileApps.png | ConnectedAppService.ListConnectedApps, AddToken, ReplaceToken, StartOAuth, TestConnectedApp, RemoveConnectedApp |
| ProfileAccess.png | ProfileService.ListAccess, GetProfile |
| ProfileAccessMcp.png | ProfileService.ListAccess, GetProfile |
| ProfileAccessAgents.png | ProfileService.ListAccess, GetProfile |
| PhoneHome.png | ChatService.CreateChat, SendMessage; picker |
| PhoneChat.png | ChatService.GetChat, SendMessage, StreamChat, CancelTurn; InboxService.Approve, Reject |
| PhoneInbox.png | InboxService.ListApprovals, ListRuns, Approve; ChatService.GetChat |
| PhonePicker.png | picker; ChatService.CreateChat |
| PhoneDrawer.png | ChatService.ListChats; InboxService.ListApprovals; ProfileService.GetProfile |
| TabletChat.png | ChatService.GetChat, SendMessage, StreamChat, CancelTurn; InboxService.Approve, Reject; picker |
| TabletInbox.png | InboxService.ListApprovals, ListRuns, Approve; ChatService.GetChat |

## Plain HTTP boundaries

The following are intentionally not RPCs; exact routes other than those named
in the design are determined by their owning tasks:

* OIDC login, callback, logout and refresh, plus connected-app OAuth callback.
* `/api/config`, `/branding/custom.css`, `manifest.webmanifest`, branding icons.
* `/api/agents/{name}/icon`.
* Attachment upload and download (including Android share target); file metadata
  is represented by `Attachment`, but upload response shape is deferred to T13.
* Voice transcription and speech audio endpoints; their HTTP formats are deferred
  to T35.
* Signed automation webhooks and GitHub PR webhooks.
* A2A push-notification callbacks and Web Push subscription/action endpoints.

`ConfigService` is not a replacement for the public bootstrap `/api/config`.
This is the first real v1 schema; the scaffold health service is intentionally
removed. CI skips `proto-breaking` only while that placeholder exists on main.
