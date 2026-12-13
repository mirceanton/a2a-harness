# Composer and target pickers · T15

`Composer.svelte` — the message input with an integrated target picker, MCP
picker, `@`-mention suggestions, attach, dictate, voice-mode and send buttons.
T14 (chat view, `routes/chat/`) mounts it inside a chat, and `routes/+page.svelte`
mounts it on the home page. The component lives here and owns no other routes.

## Props (`Svelte 5 runes`)

```ts
mode: 'new' | 'chat';
target?: Target;                 // proto Target; undefined → no selection yet
locked?: boolean;                // target locked after first message
disabled?: boolean;              // turn running or waiting for approval
attachmentsAvailable?: boolean; // deployment config; defaults to catalog response
onsubmit: (msg: { text: string; target: Target; attachments: File[] }) =>
  void | Promise<void>;
ontargetchange?: (t: Target) => void; // model chats may change model/MCP mid-chat
voiceCaps?: VoiceCapabilities;   // deployment's transcription, speech, and audio limits
onvoiceturn?: (text: string, target: Target, signal: AbortSignal) => Promise<string>;
```

## Behaviour

- **Target picker**: models first (from `ListModels`), then agents/teams
  (`ListAgents`), each with icon, name and description. A teal checkmark marks
  the selection. Default in a new chat = the first model (callers may override
  by passing a pre-selected `target`).

- **MCP picker** ("2 MCPs"): only shown when the target is a model. Multi-select
  from `ListMcpServers`. Each row shows a monospace name and description with a
  checkbox.

- **Locked modes**: when `locked` and the target is an agent, no model/MCP
  picker is shown. When `locked` and the target is a model, the model and MCP
  pickers stay changeable (they emit `ontargetchange`), but switching to an
  agent is not offered.

- **`@` suggestions**: only when `mode='new'`, the caret is at position 0
  (in the first token), and the text starts with `@`. Typing `@ho` filters
  agents/teams; choosing one sets the target and inserts `@name `. Never
  offered in `mode='chat'` or mid-text.

- **Attach**: disabled when storage is unavailable or the selected target is
  text-only. Selected files show as chips below the input
  (upload itself is T13's).

- **Dictate / Voice**: use the deployment's transcription capabilities; disabled
  with an explanation if unavailable. Dictation inserts at the caret. Voice
  mode sends turns through the chat and can play each reply before listening again.

- **Keyboard**: Enter sends, Shift+Enter inserts a newline. IME composition is
  ignored (only completed keystrokes trigger send). Textarea autosizes up to
  a max height. Send is disabled when the text and files are both empty.

- **Responsive**:
  - Desktop / tablet: pickers open as popovers anchored above the target/MCP
    buttons (absolute positioning inside a `position: relative` wrapper).
  - Phone (< 640px): pickers open as bottom sheets with a drag handle,
    scrim overlay, and 52px (≥ 44px) tap rows.
  - Keyboard: arrow keys + Enter in lists, Escape closes, focus returns to the
    trigger button.
