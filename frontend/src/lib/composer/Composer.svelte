<script lang="ts">
  import { create } from "@bufbuild/protobuf";
  import type { Target } from "#lib/gen/harness/v1/common_pb.ts";
  import {
    ModelTargetSchema,
    AgentTargetSchema,
    TargetSchema,
  } from "#lib/gen/harness/v1/common_pb.ts";
  import type {
    Model,
    Agent,
    McpServer,
  } from "#lib/gen/harness/v1/agent_pb.ts";
  import { clients } from "#lib/api/clients.ts";
  import { onMount, tick } from "svelte";
  import { svgPath } from "./icons";
  import { agentInitials, agentAvatarStyle } from "./avatar";
  import PickerAvatar from "./PickerAvatar.svelte";
  import { NO_VOICE, type VoiceCapabilities } from "#lib/voice/api.ts";
  import {
    captureFromGesture,
    recordingSupported,
    RECORDING_UNSUPPORTED,
    type Capture,
  } from "#lib/voice/audio.ts";
  import {
    claimCapture,
    discardCapture,
    offerCapture,
  } from "#lib/voice/handoff.ts";
  import { VoiceSession, type VoicePhase } from "#lib/voice/session.ts";

  // ── Props ─────────────────────────────────────────────────────
  let {
    mode = "new",
    target = undefined as Target | undefined,
    locked = false,
    disabled = false,
    initialText = "",
    attachmentsAvailable,
    onsubmit,
    ontargetchange,
    voiceCaps = NO_VOICE,
    voiceChatId,
    createVoiceChat,
    navigateToVoiceChat,
    onvoiceturn,
    onvoiceactive,
  }: {
    mode: "new" | "chat";
    target?: Target;
    locked?: boolean;
    disabled?: boolean;
    initialText?: string;
    attachmentsAvailable?: boolean;
    onsubmit: (msg: {
      text: string;
      target: Target;
      attachments: File[];
    }) => void | boolean | Promise<void | boolean>;
    ontargetchange?: (t: Target) => void;
    voiceCaps?: VoiceCapabilities;
    voiceChatId?: string;
    createVoiceChat?: (target: Target, signal: AbortSignal) => Promise<string>;
    navigateToVoiceChat?: (id: string) => Promise<void>;
    onvoiceturn?: (
      text: string,
      target: Target,
      signal: AbortSignal,
    ) => Promise<string>;
    onvoiceactive?: (active: boolean) => void;
  } = $props();

  // ── State ─────────────────────────────────────────────────────
  let text = $derived(initialText);
  let files = $state<File[]>([]);
  let open = $state<"target" | "mcp" | null>(null);
  let models = $state<Model[]>([]);
  let agents = $state<Agent[]>([]);
  let catalogAttachments = $state(false);
  let mcps = $state<McpServer[]>([]);
  let selectedMcpIds = $state<string[]>([]);
  let composing = $state(false); // true during IME composition
  let submitting = $state(false);
  let isPhone = $state(false);
  let textarea = $state<HTMLTextAreaElement>();
  let container = $state<HTMLDivElement>();
  let targetTrigger = $state<HTMLButtonElement>();
  let mcpTrigger = $state<HTMLButtonElement>();
  let mentionDismissed = $state(false);
  let voicePhase = $state<VoicePhase>("idle");
  let voiceError = $state("");
  let micSupported = $state(false);
  let voiceActive = $derived(voicePhase !== "idle");
  const voiceSession = new VoiceSession((phase, error) => {
    const changed = (phase === "idle") !== (voicePhase === "idle");
    voicePhase = phase;
    voiceError = error ?? "";
    if (changed) onvoiceactive?.(phase !== "idle");
  });
  const voiceLabel: Record<VoicePhase, string> = {
    idle: "",
    opening: "Opening microphone…",
    "opening-chat": "Opening chat…",
    recording: "Recording dictation…",
    listening: "Listening…",
    transcribing: "Transcribing…",
    waiting: "Waiting for a reply…",
    speaking: "Reading reply aloud…",
  };
  let dictateReason = $derived(
    !voiceCaps.transcription
      ? voiceCaps.transcriptionReason || "Dictation is not configured"
      : !micSupported
        ? RECORDING_UNSUPPORTED
        : "",
  );
  let voiceReason = $derived(
    !voiceCaps.transcription
      ? voiceCaps.transcriptionReason ||
          "Voice mode requires a configured transcription service"
      : !micSupported
        ? RECORDING_UNSUPPORTED
        : !target
          ? "Choose an agent or model to start voice mode"
          : "",
  );

  function insertDictation(transcript: string) {
    const start = textarea?.selectionStart ?? text.length;
    const end = textarea?.selectionEnd ?? text.length;
    const left = text.slice(0, start);
    const right = text.slice(end);
    const prefix = left && /\S$/.test(left) ? " " : "";
    const suffix = /^\S/.test(right) && !/^[.,!?;:)]/.test(right) ? " " : "";
    text = left + prefix + transcript + suffix + right;
    mentionDismissed = false;
    void tick().then(() => {
      if (!textarea) return;
      autoresize();
      textarea.focus();
      const caret = left.length + prefix.length + transcript.length;
      textarea.setSelectionRange(caret, caret);
    });
  }

  function dictate() {
    if (voicePhase === "recording") {
      voiceSession.finishRecording();
      return;
    }
    try {
      void voiceSession.start({
        kind: "dictation",
        capture: captureFromGesture(),
        caps: voiceCaps,
        insert: insertDictation,
      });
    } catch (err) {
      voiceError = err instanceof Error ? err.message : String(err);
    }
  }

  function startVoice(capture?: Capture, firstText?: string) {
    if (
      !target ||
      (!onvoiceturn && !(createVoiceChat && navigateToVoiceChat))
    ) {
      capture?.close();
      return;
    }
    try {
      const input = capture ?? captureFromGesture();
      const activeTarget = target;
      const send = onvoiceturn;
      const createChat = createVoiceChat;
      const navigate = navigateToVoiceChat;
      if (send) {
        void voiceSession.start({
          kind: "voice",
          capture: input,
          firstText,
          caps: voiceCaps,
          send: (text, signal) => send(text, target ?? activeTarget, signal),
        });
      } else if (createChat && navigate) {
        void voiceSession.start({
          kind: "new-chat",
          capture: input,
          caps: voiceCaps,
          create: (signal) => createChat(activeTarget, signal),
          open: async (id, opened, text) => {
            offerCapture(id, opened, text);
            try {
              await navigate(id);
            } catch (err) {
              discardCapture(id);
              throw err;
            }
          },
        });
      }
    } catch (err) {
      voiceError = err instanceof Error ? err.message : String(err);
    }
  }

  function stopWhenHidden() {
    if (document.hidden) voiceSession.stop();
  }

  // Sync selectedMcpIds from target prop
  $effect(() => {
    if (target?.target.case === "model") {
      selectedMcpIds = target.target.value.mcpServerIds ?? [];
    } else {
      selectedMcpIds = [];
    }
  });

  // Derive current target kind
  let isModel = $derived(!target || target.target.case === "model");
  let isAgent = $derived(target?.target.case === "agent");
  let selectedModelId = $derived(
    target?.target.case === "model" ? target.target.value.modelId : "",
  );
  let selectedAgentName = $derived(
    target?.target.case === "agent" ? target.target.value.name : "",
  );

  // ── Data loading ──────────────────────────────────────────────
  onMount(() => {
    micSupported = recordingSupported();
    const incoming = voiceChatId ? claimCapture(voiceChatId) : undefined;
    if (incoming) {
      if (document.hidden) incoming.capture.close();
      else startVoice(incoming.capture, incoming.text);
    }
    document.addEventListener("visibilitychange", stopWhenHidden);
    // Load data in an async IIFE (avoid returning a promise with cleanup)
    void (async () => {
      try {
        const [m, a, s] = await Promise.allSettled([
          clients.agent.listModels({}),
          clients.agent.listAgents({ pageSize: 200 }),
          clients.agent.listMcpServers({}),
        ]);
        if (m.status === "fulfilled") models = m.value.models;
        if (a.status === "fulfilled") {
          agents = a.value.agents;
          catalogAttachments = a.value.attachmentsAvailable;
        }
        if (s.status === "fulfilled") mcps = s.value.servers;
        // Default target: first model if none provided
        if (!target && models.length > 0) {
          const d = models[0];
          target = create(TargetSchema, {
            target: {
              case: "model",
              value: create(ModelTargetSchema, {
                modelId: d.id,
                mcpServerIds: [],
              }),
            },
          });
          selectedMcpIds = [];
          ontargetchange?.(target);
        }
      } catch {
        /* mock or backend not reachable – picker will be empty */
      }
    })();

    isPhone = window.innerWidth < 640;
    // Fit the box to its content even before the first input: rows alone can
    // leave a stray scrollbar when pixel metrics round (browser zoom / UI
    // scale) or when the webfont swaps in after layout.
    autoresize();
    void document.fonts?.ready.then(() => autoresize());
    const onResize = () => {
      isPhone = window.innerWidth < 640;
    };
    const outside = (e: MouseEvent) => {
      if (!(open || mentionOpen) || !(e.target instanceof Node)) return;
      const picker = container?.querySelector(isPhone ? ".sheet" : ".popover");
      if (
        picker?.contains(e.target) ||
        targetTrigger?.contains(e.target) ||
        mcpTrigger?.contains(e.target)
      )
        return;
      closePicker();
    };
    const escape = (e: KeyboardEvent) => {
      if (e.key === "Escape" && (open || mentionOpen)) {
        e.preventDefault();
        closePicker();
      }
    };
    window.addEventListener("resize", onResize);
    document.addEventListener("click", outside);
    document.addEventListener("keydown", escape);
    return () => {
      window.removeEventListener("resize", onResize);
      document.removeEventListener("click", outside);
      document.removeEventListener("keydown", escape);
      document.removeEventListener("visibilitychange", stopWhenHidden);
      voiceSession.stop();
    };
  });

  // ── Helpers ───────────────────────────────────────────────────
  function emitTarget(t: Target) {
    target = t;
    ontargetchange?.(t);
  }

  function pickModel(model: Model) {
    emitTarget(
      create(TargetSchema, {
        target: {
          case: "model",
          value: create(ModelTargetSchema, {
            modelId: model.id,
            mcpServerIds: selectedMcpIds,
          }),
        },
      }),
    );
    open = null;
  }

  function pickAgent(agent: Agent) {
    emitTarget(
      create(TargetSchema, {
        target: {
          case: "agent",
          value: create(AgentTargetSchema, {
            name: agent.name,
            kind: agent.kind,
          }),
        },
      }),
    );
    open = null;
  }

  function toggleMcp(id: string) {
    const exists = selectedMcpIds.includes(id);
    const next = exists
      ? selectedMcpIds.filter((x) => x !== id)
      : [...selectedMcpIds, id];
    selectedMcpIds = next;
    if (isModel) {
      emitTarget(
        create(TargetSchema, {
          target: {
            case: "model",
            value: create(ModelTargetSchema, {
              modelId: selectedModelId,
              mcpServerIds: next,
            }),
          },
        }),
      );
    }
  }

  // ── Mention logic ─────────────────────────────────────────────
  function mentionMatch(): RegExpExecArray | null {
    if (mode !== "new") return null;
    // Only at the start of the first token
    if (!/^(?:@[\w-]*)?$/.test(text.trim())) return null;
    return /^@([\w-]*)$/.exec(text.trim());
  }

  let mentionResults = $derived(
    (() => {
      const mm = mentionMatch();
      if (!mm) return [];
      const q = mm[1].toLowerCase();
      return agents.filter(
        (a) => a.name.includes(q) || a.displayName?.includes(q),
      );
    })(),
  );

  let mentionOpen = $derived(
    open === null && !mentionDismissed && mentionResults.length > 0,
  );

  function applyMention(agent: Agent) {
    pickAgent(agent);
    text = `@${agent.name} `;
    mentionDismissed = true;
    // Focus textarea
    textarea?.focus();
    textarea?.setSelectionRange(text.length, text.length);
  }

  // ── MCP label ─────────────────────────────────────────────────
  let mcpLabel = $derived(
    (() => {
      const c = selectedMcpIds.length;
      if (c === 0) return "No tools";
      if (c === 1) return "1 MCP";
      return `${c} MCPs`;
    })(),
  );

  // ── Target label ──────────────────────────────────────────────
  let targetLabel = $derived(
    (() => {
      if (isAgent) {
        const ag = agents.find((a) => a.name === selectedAgentName);
        return ag?.displayName || selectedAgentName;
      }
      const m = models.find((m) => m.id === selectedModelId);
      return m?.displayName || "Model";
    })(),
  );

  let attachedAgent = $derived(
    isAgent ? agents.find((a) => a.name === selectedAgentName) : undefined,
  );

  // The backend gives a leading @agent precedence over the picker on the first turn.
  let mentionedName = $derived(
    !locked
      ? /^@([A-Za-z0-9][A-Za-z0-9._-]*)(?:[ \t\n\f\r]|$)/.exec(text.trim())?.[1]
      : undefined,
  );
  let fileTarget = $derived(mentionedName || selectedAgentName);
  let fileModes = $derived(
    agents.find((agent) => agent.name === fileTarget)?.acceptedInputTypes ?? [],
  );
  let attachReason = $derived(
    !(attachmentsAvailable ?? catalogAttachments)
      ? "Attachments are unavailable on this deployment"
      : fileTarget &&
          !fileModes.some((mode) => {
            const type = mode.trim().toLowerCase();
            return type !== "" && type !== "text" && type !== "text/plain";
          })
        ? "This target does not accept file attachments"
        : "",
  );
  // ── Show/hide pickers ─────────────────────────────────────────
  let showMcp = $derived(target?.target.case === "model");
  let showTargetPicker = $derived(!locked || (locked && isModel));
  // When locked as model, only show models in the picker
  let visibleModels = $derived(locked && isModel ? models : models);
  let visibleAgents = $derived(locked && isModel ? [] : agents);

  let canSend = $derived(
    !!target &&
      (text.trim().length > 0 || files.length > 0) &&
      !(files.length && attachReason) &&
      !disabled &&
      !voiceActive &&
      !submitting,
  );

  // ── Autosize textarea ────────────────────────────────────────
  function autoresize() {
    const el = textarea;
    if (!el) return;
    el.style.height = "auto";
    el.style.height = Math.min(el.scrollHeight, 200) + "px";
  }

  // rows follows mode and viewport; refit so a stale height never scrolls.
  $effect(() => {
    void mode;
    void isPhone;
    void tick().then(() => autoresize());
  });

  // ── Keyboard ─────────────────────────────────────────────────
  function onKeydown(e: KeyboardEvent) {
    if (e.key === "Enter" && !e.shiftKey && !composing) {
      e.preventDefault();
      if (canSend) doSubmit();
    }
    // Arrow key navigation in popovers is handled by the browser on real <menu>.
  }

  async function doSubmit() {
    if (!canSend || !target) return;
    const originalText = text;
    const originalFiles = files;
    submitting = true;
    let failed = false;
    try {
      if (
        (await onsubmit({ text: text.trim(), target, attachments: files })) !==
        false
      ) {
        if (text === originalText) text = "";
        if (files === originalFiles) files = [];
      } else {
        failed = true;
      }
    } finally {
      submitting = false;
      if (failed) {
        await tick();
        if (textarea && !textarea.disabled) {
          textarea.focus();
          textarea.setSelectionRange(text.length, text.length);
        }
      }
    }
  }

  function closePicker() {
    const trigger =
      open === "target"
        ? targetTrigger
        : open === "mcp"
          ? mcpTrigger
          : textarea;
    if (mentionResults.length) mentionDismissed = true;
    open = null;
    trigger?.focus();
  }

  // ── File handling ────────────────────────────────────────────
  function onAttachClick() {
    const input = document.createElement("input");
    input.type = "file";
    input.multiple = true;
    input.onchange = () => {
      if (input.files && !attachReason)
        files = [...files, ...Array.from(input.files)];
    };
    input.click();
  }

  function removeFile(idx: number) {
    files = files.filter((_, i) => i !== idx);
  }

  // ── Placeholder ──────────────────────────────────────────────
  let placeholder = $derived(
    (() => {
      if (mode === "chat") return "Reply…";
      return isAgent
        ? `Message ${targetLabel}…`
        : "Ask anything, or type @ to bring in an agent";
    })(),
  );

  // ── Guard against no data yet ─────────────────────────────────
  let ready = $derived(models.length > 0 || agents.length > 0);
</script>

<div
  bind:this={container}
  class="composer-outer"
  class:chat-mode={mode === "chat"}
>
  <!-- Mention picker -->
  {#if mentionOpen && !isPhone}
    <div
      role="listbox"
      aria-label="Delegate to an agent"
      class="popover picker-mention"
    >
      <div class="picker-heading">Delegate to an agent</div>
      {#each mentionResults as a (a.name)}
        <button
          type="button"
          role="option"
          aria-selected={false}
          class="picker-item mention-item"
          onclick={() => applyMention(a)}
          onkeydown={(e) => {
            if (e.key === "Enter") applyMention(a);
          }}
        >
          <PickerAvatar name={a.name} iconUrl={a.iconUrl} />
          <span class="item-name" title={a.description}>
            @{a.name}
          </span>
        </button>
      {/each}
    </div>
  {/if}

  <!-- Target picker -->
  {#if open === "target" && !isPhone}
    <div role="menu" aria-label="Model or agent" class="popover picker-target">
      {#if visibleModels.length > 0}
        <div class="picker-heading">Models</div>
        {#each visibleModels as m (m.id)}
          <button
            type="button"
            role="menuitemradio"
            aria-checked={selectedModelId === m.id}
            class="picker-item"
            onclick={() => pickModel(m)}
          >
            <span class="item-icon model-icon">
              <svg
                aria-hidden="true"
                width="14"
                height="14"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                stroke-width="1.75"
                stroke-linecap="round"
                stroke-linejoin="round"
              >
                <path d={svgPath("chat")} />
              </svg>
            </span>
            <span class="item-name">{m.displayName}</span>
            <span class="item-desc">{m.description}</span>
            {#if selectedModelId === m.id}
              <span class="checkmark">
                <svg
                  aria-hidden="true"
                  width="16"
                  height="16"
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="currentColor"
                  stroke-width="1.75"
                  stroke-linecap="round"
                  stroke-linejoin="round"
                >
                  <path d={svgPath("check")} />
                </svg>
              </span>
            {/if}
          </button>
        {/each}
      {/if}
      {#if visibleAgents.length > 0}
        <div class="picker-heading section-agents">Agents</div>
        {#each visibleAgents as a (a.name)}
          <button
            type="button"
            role="menuitemradio"
            aria-checked={selectedAgentName === a.name}
            class="picker-item"
            onclick={() => pickAgent(a)}
          >
            <PickerAvatar name={a.name} iconUrl={a.iconUrl} />
            <span class="item-name" title={a.description}>
              {a.displayName || a.name}
            </span>
            {#if selectedAgentName === a.name}
              <span class="checkmark">
                <svg
                  aria-hidden="true"
                  width="16"
                  height="16"
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="currentColor"
                  stroke-width="1.75"
                  stroke-linecap="round"
                  stroke-linejoin="round"
                >
                  <path d={svgPath("check")} />
                </svg>
              </span>
            {/if}
          </button>
        {/each}
      {/if}
    </div>
  {/if}

  <!-- MCP picker -->
  {#if open === "mcp" && !isPhone && showMcp}
    <div role="menu" aria-label="MCP servers" class="popover picker-mcp">
      <div class="picker-heading">MCP servers</div>
      {#each mcps as s (s.id)}
        <button
          type="button"
          role="menuitemcheckbox"
          aria-checked={selectedMcpIds.includes(s.id)}
          class="picker-item"
          onclick={() => toggleMcp(s.id)}
        >
          <span class="mono item-name" style="font-size:var(--text-sm)">
            {s.name}
          </span>
          <span class="item-desc">{s.description}</span>
          <span
            class="checkbox-box"
            class:checked={selectedMcpIds.includes(s.id)}
          >
            {#if selectedMcpIds.includes(s.id)}
              <svg
                aria-hidden="true"
                width="14"
                height="14"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                stroke-width="1.75"
                stroke-linecap="round"
                stroke-linejoin="round"
              >
                <path d={svgPath("check")} />
              </svg>
            {/if}
          </span>
        </button>
      {/each}
    </div>
  {/if}

  <!-- File chips -->
  {#if files.length > 0}
    {#if attachReason}<p class="attachment-hint" role="status">
        {attachReason}. Remove the selected files to send.
      </p>{/if}
    <div class="file-chips">
      {#each files as f, i (i)}
        <span class="chip">
          <svg
            aria-hidden="true"
            width="12"
            height="12"
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            stroke-width="1.75"
            stroke-linecap="round"
            stroke-linejoin="round"
          >
            <path
              d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8z"
            /><path d="M14 3v5h5" />
          </svg>
          <span class="chip-name">{f.name}</span>
          <button
            type="button"
            aria-label="Remove {f.name}"
            class="chip-remove"
            onclick={() => removeFile(i)}
          >
            <svg
              aria-hidden="true"
              width="12"
              height="12"
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              stroke-width="1.75"
              stroke-linecap="round"
              stroke-linejoin="round"
            >
              <path d="M6 6l12 12M18 6L6 18" />
            </svg>
          </button>
        </span>
      {/each}
    </div>
  {/if}

  <!-- Composer input area -->
  <div
    class="composer"
    class:composer-phone={isPhone}
    class:composer-desktop={!isPhone}
  >
    <label for="cmp" class="sr-only">Message</label>
    <textarea
      bind:this={textarea}
      id="cmp"
      class="cmp-input"
      class:cmp-input-phone={isPhone}
      class:cmp-input-desktop={!isPhone}
      rows={isPhone ? 1 : mode === "new" ? 3 : 2}
      {placeholder}
      value={text}
      {disabled}
      oninput={(e) => {
        text = e.currentTarget.value;
        mentionDismissed = false;
        autoresize();
      }}
      onkeydown={onKeydown}
      oncompositionstart={() => {
        composing = true;
      }}
      oncompositionend={() => {
        composing = false;
      }}></textarea>

    {#if voiceActive}
      <div class="voice-status">
        <span role="status">{voiceLabel[voicePhase]}</span>
        <button
          type="button"
          class="pk voice-stop"
          onclick={() => voiceSession.stop()}
        >
          Stop voice
        </button>
      </div>
    {/if}
    {#if voiceError}<p class="voice-error" role="alert">{voiceError}</p>{/if}

    <div class="composer-bar">
      <!-- Attach -->
      <button
        type="button"
        class="icon-btn"
        aria-label={attachReason
          ? `Attach unavailable: ${attachReason}`
          : "Attach files"}
        title={attachReason || undefined}
        disabled={!!attachReason || disabled || submitting}
        onclick={onAttachClick}
      >
        <svg
          aria-hidden="true"
          width={isPhone ? 20 : 16}
          height={isPhone ? 20 : 16}
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          stroke-width="1.75"
          stroke-linecap="round"
          stroke-linejoin="round"
        >
          <path d={svgPath("attach")} />
        </svg>
      </button>

      <!-- Target button -->
      {#if showTargetPicker && ready}
        <button
          type="button"
          class="pk"
          bind:this={targetTrigger}
          aria-haspopup="menu"
          aria-expanded={open === "target"}
          onclick={() => {
            open = open === "target" ? null : "target";
          }}
        >
          {#if isAgent && attachedAgent}
            <span
              aria-hidden="true"
              style={agentAvatarStyle(attachedAgent.name)}
            >
              {agentInitials(attachedAgent.name)}
            </span>
          {/if}
          <span>{targetLabel}</span>
          <svg
            aria-hidden="true"
            width="14"
            height="14"
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            stroke-width="1.75"
            stroke-linecap="round"
            stroke-linejoin="round"
          >
            <path d={svgPath("chevronDown")} />
          </svg>
        </button>
      {/if}

      <!-- MCP button -->
      {#if showMcp && ready}
        <button
          type="button"
          class="pk"
          bind:this={mcpTrigger}
          aria-haspopup="menu"
          aria-expanded={open === "mcp"}
          onclick={() => {
            open = open === "mcp" ? null : "mcp";
          }}
        >
          <svg
            aria-hidden="true"
            width="14"
            height="14"
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            stroke-width="1.75"
            stroke-linecap="round"
            stroke-linejoin="round"
          >
            <path d={svgPath("mcp")} />
          </svg>
          <span>{mcpLabel}</span>
          <svg
            aria-hidden="true"
            width="14"
            height="14"
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            stroke-width="1.75"
            stroke-linecap="round"
            stroke-linejoin="round"
          >
            <path d={svgPath("chevronDown")} />
          </svg>
        </button>
      {/if}

      <!-- @ hint -->
      {#if mode === "new" && !isAgent && !isPhone}
        <span class="at-hint">
          <svg
            aria-hidden="true"
            width="13"
            height="13"
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            stroke-width="1.75"
            stroke-linecap="round"
            stroke-linejoin="round"
          >
            <path d={svgPath("@")} />
          </svg>
          to delegate
        </span>
      {/if}

      <div class="spacer"></div>

      <!-- Dictate -->
      <button
        type="button"
        class="icon-btn"
        aria-label={voicePhase === "recording" ? "Finish dictation" : "Dictate"}
        title={dictateReason || undefined}
        disabled={voicePhase !== "recording" &&
          (!!dictateReason || voiceActive || disabled || submitting)}
        onclick={dictate}
      >
        <svg
          aria-hidden="true"
          width={isPhone ? 20 : 16}
          height={isPhone ? 20 : 16}
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          stroke-width="1.75"
          stroke-linecap="round"
          stroke-linejoin="round"
        >
          <rect x="9" y="3" width="6" height="11" rx="3" /><path
            d="M5 11a7 7 0 0 0 14 0M12 18v3"
          />
        </svg>
      </button>

      <!-- Voice mode -->
      <button
        type="button"
        class="icon-btn"
        aria-label="Voice mode"
        title={voiceReason || undefined}
        disabled={!!voiceReason ||
          voiceActive ||
          disabled ||
          submitting ||
          !(onvoiceturn || createVoiceChat)}
        onclick={() => startVoice()}
      >
        <svg
          aria-hidden="true"
          width={isPhone ? 20 : 16}
          height={isPhone ? 20 : 16}
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          stroke-width="1.75"
          stroke-linecap="round"
          stroke-linejoin="round"
        >
          <path d={svgPath("voice")} />
        </svg>
      </button>

      <!-- Send -->
      <button
        type="button"
        aria-label="Send"
        class="send-btn"
        class:send-btn-phone={isPhone}
        disabled={!canSend}
        onclick={doSubmit}
      >
        <svg
          aria-hidden="true"
          width="18"
          height="18"
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          stroke-width="1.75"
          stroke-linecap="round"
          stroke-linejoin="round"
        >
          <path d={svgPath("send")} />
        </svg>
      </button>
    </div>
  </div>

  <!-- Phone bottom-sheet scrim + picker -->
  {#if isPhone && (open !== null || mentionOpen)}
    <button
      type="button"
      class="scrim"
      aria-label="Close picker"
      onclick={closePicker}
    ></button>
    <div
      role="dialog"
      aria-label={{ target: "Choose a model or agent", mcp: "MCP servers" }[
        open ?? "target"
      ]}
      class="sheet"
    >
      <div aria-hidden="true" class="sheet-handle"></div>
      {#if open === "target"}
        {#if visibleModels.length > 0}
          <div class="picker-heading sheet-heading">Models</div>
          {#each visibleModels as m (m.id)}
            <button
              type="button"
              role="menuitemradio"
              aria-checked={selectedModelId === m.id}
              class="sheet-item"
              class:sheet-item-on={selectedModelId === m.id}
              onclick={() => pickModel(m)}
            >
              <span class="sheet-icon">
                <svg
                  aria-hidden="true"
                  width="18"
                  height="18"
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="currentColor"
                  stroke-width="1.75"
                  stroke-linecap="round"
                  stroke-linejoin="round"
                >
                  <path d={svgPath("chat")} />
                </svg>
              </span>
              <span class="sheet-text">
                <span class="sheet-name">{m.displayName}</span>
                <span class="sheet-desc">{m.description}</span>
              </span>
              {#if selectedModelId === m.id}
                <span class="checkmark">
                  <svg
                    aria-hidden="true"
                    width="18"
                    height="18"
                    viewBox="0 0 24 24"
                    fill="none"
                    stroke="currentColor"
                    stroke-width="1.75"
                    stroke-linecap="round"
                    stroke-linejoin="round"
                  >
                    <path d={svgPath("check")} />
                  </svg>
                </span>
              {/if}
            </button>
          {/each}
        {/if}
        {#if visibleAgents.length > 0}
          <div class="picker-heading sheet-heading section-agents">Agents</div>
          {#each visibleAgents as a (a.name)}
            <button
              type="button"
              role="menuitemradio"
              aria-checked={selectedAgentName === a.name}
              class="sheet-item"
              class:sheet-item-on={selectedAgentName === a.name}
              onclick={() => pickAgent(a)}
            >
              <PickerAvatar name={a.name} iconUrl={a.iconUrl} size={34} />
              <span class="sheet-text">
                <span class="sheet-name" title={a.description}>
                  {a.displayName || a.name}
                </span>
              </span>
              {#if selectedAgentName === a.name}
                <span class="checkmark">
                  <svg
                    aria-hidden="true"
                    width="18"
                    height="18"
                    viewBox="0 0 24 24"
                    fill="none"
                    stroke="currentColor"
                    stroke-width="1.75"
                    stroke-linecap="round"
                    stroke-linejoin="round"
                  >
                    <path d={svgPath("check")} />
                  </svg>
                </span>
              {/if}
            </button>
          {/each}
        {/if}
      {:else if open === "mcp"}
        <div class="picker-heading sheet-heading">MCP servers</div>
        {#each mcps as s (s.id)}
          <button
            type="button"
            role="menuitemcheckbox"
            aria-checked={selectedMcpIds.includes(s.id)}
            class="sheet-item"
            class:sheet-item-on={selectedMcpIds.includes(s.id)}
            onclick={() => toggleMcp(s.id)}
          >
            <span class="mono sheet-name" style="font-size:var(--text-md)">
              {s.name}
            </span>
            <span class="sheet-desc" style="flex:1">{s.description}</span>
            <span class="sheet-checkbox">
              {#if selectedMcpIds.includes(s.id)}
                <svg
                  aria-hidden="true"
                  width="16"
                  height="16"
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="currentColor"
                  stroke-width="1.75"
                  stroke-linecap="round"
                  stroke-linejoin="round"
                >
                  <path d={svgPath("check")} />
                </svg>
              {/if}
            </span>
          </button>
        {/each}
      {:else if mentionOpen}
        <div class="picker-heading sheet-heading">Delegate to an agent</div>
        {#each mentionResults as a (a.name)}
          <button
            type="button"
            role="option"
            aria-selected={false}
            class="sheet-item"
            onclick={() => applyMention(a)}
          >
            <PickerAvatar name={a.name} iconUrl={a.iconUrl} size={34} />
            <span class="sheet-text">
              <span class="sheet-name" title={a.description}>
                @{a.name}
              </span>
            </span>
          </button>
        {/each}
      {/if}
    </div>
  {/if}
</div>

<style>
  .composer-outer {
    position: relative;
    width: 100%;
    max-width: 720px;
  }
  .sr-only {
    position: absolute;
    left: -9999px;
  }

  /* ── Popovers (desktop/tablet) ─────────────────────────────── */
  .popover {
    position: absolute;
    z-index: 6;
    width: 300px;
    background: var(--color-surface-raised);
    border: 1px solid var(--color-border-strong);
    border-radius: var(--radius-lg);
    padding: 6px;
    box-shadow: var(--shadow-popover);
    max-height: 420px;
    overflow-y: auto;
  }
  .picker-target {
    top: calc(100% + 8px);
    left: 44px;
  }
  .picker-mcp {
    top: calc(100% + 8px);
    left: 160px;
  }
  .chat-mode .popover {
    top: auto;
    bottom: calc(100% + 8px);
  }
  .picker-mention {
    top: calc(100% + 8px);
    left: 16px;
    width: 320px;
  }
  .picker-heading {
    font-size: var(--text-xs);
    font-weight: 500;
    color: var(--color-text-subtle);
    padding: 6px 10px 4px;
  }
  .section-agents {
    border-top: 1px solid var(--color-border);
    margin-top: 4px;
    padding-top: 10px;
  }
  .picker-item {
    width: 100%;
    display: flex;
    align-items: center;
    gap: 10px;
    height: 36px;
    padding: 0 10px;
    border: 0;
    border-radius: var(--radius-sm);
    background: transparent;
    color: var(--color-text);
    text-align: left;
    cursor: pointer;
    font: var(--text-sm) var(--font-sans);
  }
  .picker-item:hover {
    background: var(--color-surface-active);
  }
  .mention-item {
    height: 40px;
  }
  .item-icon {
    width: 20px;
    display: inline-flex;
    justify-content: center;
    color: var(--color-text-subtle);
    flex-shrink: 0;
  }
  .model-icon {
    color: var(--color-text-subtle);
  }
  .item-name {
    font-weight: 500;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .item-desc {
    min-width: 0;
    flex-grow: 1;
    font-size: var(--text-xs);
    color: var(--color-text-subtle);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .checkmark {
    color: var(--color-accent);
    display: inline-flex;
    flex-shrink: 0;
  }
  .checkbox-box {
    width: 20px;
    height: 20px;
    flex-shrink: 0;
    border-radius: var(--radius-xs);
    display: inline-flex;
    align-items: center;
    justify-content: center;
    border: 1px solid var(--color-border-hover);
  }
  .checkbox-box.checked {
    background: var(--color-accent);
    color: var(--color-on-accent);
    border-color: var(--color-accent);
  }

  /* ── Composer input ─────────────────────────────────────────── */
  .composer {
    background: var(--color-surface-input);
    border: 1px solid var(--color-border-strong);
    display: flex;
    flex-direction: column;
  }
  .composer-desktop {
    border-radius: var(--radius-lg);
    padding: 14px 12px 10px 16px;
    gap: 10px;
  }
  .composer-phone {
    border-radius: var(--radius-xl);
    padding: 12px 8px 8px 14px;
    gap: 8px;
  }
  .cmp-input {
    background: transparent;
    border: 0;
    color: var(--color-text);
    font-family: var(--font-sans);
    line-height: 1.5;
    resize: none;
    outline: none;
    width: 100%;
    box-sizing: border-box;
    /* Soft-wrapped text never needs horizontal scrolling; hiding it also
       breaks the scrollbar feedback loop under fractional pixel scaling. */
    overflow-x: hidden;
  }
  .cmp-input-desktop {
    font-size: var(--text-md);
    line-height: 1.5;
  }
  .cmp-input-phone {
    font-size: var(--text-lg);
    line-height: 1.4;
  }
  .cmp-input::placeholder {
    color: var(--color-text-subtle);
  }
  .voice-status {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-2);
    color: var(--color-text-secondary);
    font-size: var(--text-sm);
  }
  .voice-error {
    margin: 0;
    color: var(--color-text-secondary);
    font-size: var(--text-sm);
  }
  .composer-phone .voice-stop {
    min-height: 44px;
  }

  /* ── Bottom bar ─────────────────────────────────────────────── */
  .composer-bar {
    display: flex;
    align-items: center;
    gap: 6px;
    flex-wrap: wrap;
  }
  .composer-phone .composer-bar {
    gap: 4px;
  }
  /* With 44px targets the bar wraps on narrow phones: keep send at the trailing edge. */
  .composer-phone .send-btn {
    margin-left: auto;
  }
  .spacer {
    flex-grow: 1;
  }

  /* ── Icon buttons (attach, dictate, voice) ──────────────────── */
  .icon-btn {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    border: 0;
    border-radius: var(--radius-sm);
    background: transparent;
    color: var(--color-text-nav);
    cursor: pointer;
  }
  .composer-desktop .icon-btn {
    width: 36px;
    height: 36px;
  }
  .composer-phone .icon-btn {
    width: 44px;
    height: 44px;
    border-radius: var(--radius-md);
  }
  .icon-btn:hover:not(:disabled) {
    background: var(--color-surface-active);
    color: var(--color-text);
  }
  .icon-btn:disabled {
    opacity: 0.4;
    cursor: not-allowed;
  }

  /* ── Pill buttons (target, MCP) ─────────────────────────────── */
  .pk {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    height: 32px;
    padding: 0 10px;
    border: 1px solid var(--color-border-strong);
    border-radius: var(--radius-sm);
    background: transparent;
    color: var(--color-text-secondary);
    font: 500 var(--text-xs) var(--font-sans);
    cursor: pointer;
    white-space: nowrap;
  }
  .composer-phone .pk {
    height: 36px;
  }
  .pk:hover {
    border-color: var(--color-border-hover);
    color: var(--color-text);
  }

  /* @ hint */
  .at-hint {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    font-size: var(--text-xs);
    color: var(--color-text-subtle);
    margin-left: 4px;
  }

  /* ── Send button ────────────────────────────────────────────── */
  .send-btn {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    border: 0;
    border-radius: var(--radius-md);
    background: var(--color-accent);
    color: var(--color-on-accent);
    cursor: pointer;
  }
  .composer-desktop .send-btn {
    width: 36px;
    height: 36px;
  }
  .send-btn-phone {
    width: 40px;
    height: 40px;
    border-radius: var(--radius-lg);
  }
  .send-btn:disabled {
    background: var(--color-border-strong);
    color: var(--color-text-subtle);
    cursor: not-allowed;
  }

  /* ── File chips ─────────────────────────────────────────────── */
  .file-chips {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    margin-bottom: 8px;
  }
  .chip {
    display: inline-flex;
    align-items: center;
    max-width: 100%;
    gap: 6px;
    border: 1px solid var(--color-border-strong);
    border-radius: var(--radius-sm);
    padding: 4px 10px;
    font-size: var(--text-xs);
    color: var(--color-text-secondary);
    background: var(--color-surface);
  }
  .chip-name {
    overflow-wrap: anywhere;
  }
  .chip > svg,
  .chip-remove {
    flex-shrink: 0;
  }
  .chip-remove {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    border: 0;
    background: transparent;
    color: var(--color-text-nav);
    cursor: pointer;
    padding: 0;
    margin-left: 2px;
  }
  .chip-remove:hover {
    color: var(--color-text);
  }

  /* ── Phone scrim & sheet ────────────────────────────────────── */
  .scrim {
    position: fixed;
    inset: 0;
    background: var(--color-overlay);
    border: 0;
    z-index: 50;
  }
  .sheet {
    position: fixed;
    left: 0;
    right: 0;
    bottom: max(0px, calc(100dvh - var(--app-height, 100dvh)));
    background: var(--color-surface-raised);
    border-radius: var(--radius-xl) var(--radius-xl) 0 0;
    border-top: 1px solid var(--color-border-strong);
    padding: 10px calc(12px + env(safe-area-inset-right))
      calc(24px + var(--safe-bottom)) calc(12px + env(safe-area-inset-left));
    display: flex;
    flex-direction: column;
    gap: 2px;
    z-index: 51;
    max-height: 70vh;
    max-height: calc(var(--app-height, 100dvh) * 0.7);
    overflow-y: auto;
    overscroll-behavior: contain;
  }
  .sheet-handle {
    flex-shrink: 0;
    width: 40px;
    height: 5px;
    border-radius: var(--radius-2xs);
    background: var(--color-border-hover);
    align-self: center;
    margin-bottom: 10px;
  }
  .sheet-heading {
    flex-shrink: 0;
    padding: 4px 8px;
  }
  .sheet-item {
    width: 100%;
    display: flex;
    align-items: flex-start;
    flex-shrink: 0;
    gap: 12px;
    min-height: 52px;
    padding: 8px;
    box-sizing: border-box;
    border: 0;
    border-radius: var(--radius-md);
    background: transparent;
    color: var(--color-text);
    text-align: left;
    font: var(--text-md) var(--font-sans);
    cursor: pointer;
  }
  .sheet-item-on {
    background: var(--color-surface-strong);
  }
  .sheet-item:hover {
    background: var(--color-surface-hover);
  }
  .sheet-icon {
    width: 28px;
    display: inline-flex;
    justify-content: center;
    color: var(--color-text-subtle);
    flex-shrink: 0;
  }
  .sheet-text {
    flex-grow: 1;
    min-width: 0;
  }
  .sheet-name {
    display: block;
    font-weight: 500;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .sheet-desc {
    display: -webkit-box;
    -webkit-box-orient: vertical;
    -webkit-line-clamp: 2;
    overflow: hidden;
    overflow-wrap: anywhere;
    line-height: 1.4;
    font-size: var(--text-xs);
    color: var(--color-text-subtle);
  }
  .sheet-checkbox {
    width: 24px;
    height: 24px;
    flex-shrink: 0;
    border-radius: var(--radius-xs);
    display: inline-flex;
    align-items: center;
    justify-content: center;
    border: 1px solid var(--color-border-hover);
    color: var(--color-accent);
  }
  .sheet-item-on .sheet-checkbox {
    background: var(--color-accent);
    color: var(--color-on-accent);
    border-color: var(--color-accent);
  }

  /* Mono font */
  .mono {
    font-family: var(--font-mono);
  }
</style>
