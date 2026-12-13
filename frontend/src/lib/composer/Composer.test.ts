import { fireEvent, render, screen, waitFor } from "@testing-library/svelte";
import { describe, expect, it, vi, beforeEach } from "vitest";
import Composer from "./Composer.svelte";
import { createMockTransport } from "../mock/handlers";
import { createClient } from "@connectrpc/connect";
import { AgentService } from "../gen/harness/v1/agent_pb";
import type { Target } from "../gen/harness/v1/common_pb";
import { NO_VOICE } from "../voice/api";
import * as audio from "../voice/audio";

// Swap in the mock transport so ListModels/ListAgents/ListMcpServers work
import { clients } from "../api/clients";
const mock = createClient(AgentService, createMockTransport());
vi.spyOn(clients, "agent", "get").mockReturnValue(mock as typeof clients.agent);

let lastSubmit: { text: string; target: Target } | null = null;
const onsubmit = vi.fn((msg: { text: string; target: Target }) => {
  lastSubmit = msg;
});
const ontargetchange = vi.fn();

beforeEach(() => {
  lastSubmit = null;
  onsubmit.mockClear();
  ontargetchange.mockClear();
});

describe("Composer", () => {
  it("renders with default model target", async () => {
    render(Composer, { props: { mode: "new", onsubmit, ontargetchange } });
    await waitFor(() => {
      expect(screen.getByText("Sonnet 5.5")).toBeTruthy();
    });
  });

  it("opens target picker on button click", async () => {
    render(Composer, { props: { mode: "new", onsubmit, ontargetchange } });
    await waitFor(() => {
      expect(screen.getByText("Sonnet 5.5")).toBeTruthy();
    });
    const btn = screen.getByRole("button", { name: /sonnet 5.5/i });
    await fireEvent.click(btn);
    // Models section
    expect(screen.getByText("Models")).toBeTruthy();
    expect(
      screen.getByRole("menuitemradio", { name: /opus 5.5/i }),
    ).toBeTruthy();
    // Agents section
    expect(screen.getByText("Agents")).toBeTruthy();
    expect(
      screen.getByRole("menuitemradio", { name: /homelab-team/i }),
    ).toBeTruthy();
  });

  it("selects an agent from the picker", async () => {
    render(Composer, { props: { mode: "new", onsubmit, ontargetchange } });
    await waitFor(() => {
      expect(screen.getByText("Sonnet 5.5")).toBeTruthy();
    });
    // Open picker
    await fireEvent.click(screen.getByRole("button", { name: /sonnet 5.5/i }));
    // Pick homelab-team
    await fireEvent.click(
      screen.getByRole("menuitemradio", { name: /homelab-team/i }),
    );
    expect(ontargetchange).toHaveBeenCalledTimes(2); // default + pick
    const lastCall = ontargetchange.mock.calls[
      ontargetchange.mock.calls.length - 1
    ][0] as Target;
    expect(lastCall.target.case).toBe("agent");
    if (lastCall.target.case === "agent") {
      expect(lastCall.target.value.name).toBe("homelab-team");
    }
  });

  it("MCP picker only shown for model targets", async () => {
    render(Composer, { props: { mode: "new", onsubmit, ontargetchange } });
    await waitFor(() => {
      expect(screen.getByText("Sonnet 5.5")).toBeTruthy();
    });
    // MCP button visible for models
    expect(screen.getByRole("button", { name: /no tools/i })).toBeTruthy();

    // Switch to agent
    await fireEvent.click(screen.getByRole("button", { name: /sonnet 5.5/i }));
    await fireEvent.click(
      screen.getByRole("menuitemradio", { name: /homelab-team/i }),
    );
    // MCP button should be gone
    await waitFor(() => {
      expect(screen.queryByRole("button", { name: /no tools/i })).toBeNull();
    });
  });

  it("locked agent chat hides target and MCP buttons", async () => {
    const target: Target = {
      target: {
        case: "agent",
        value: { name: "homelab-team", kind: 2 }, // TEAM
      },
    } as Target;
    render(Composer, {
      props: { mode: "chat", target, locked: true, onsubmit, ontargetchange },
    });
    // No target picker button visible
    expect(screen.queryByRole("button", { name: /homelab-team/i })).toBeNull();
    // No MCP button visible
    expect(screen.queryByRole("button", { name: /mcp/i })).toBeNull();
  });

  it("locked model chat allows model change", async () => {
    const target: Target = {
      target: {
        case: "model",
        value: { modelId: "sonnet", mcpServerIds: ["kubernetes"] },
      },
    } as Target;
    render(Composer, {
      props: { mode: "chat", target, locked: true, onsubmit, ontargetchange },
    });
    await waitFor(() => {
      // Model picker IS visible
      expect(screen.getByRole("button", { name: /sonnet 5.5/i })).toBeTruthy();
    });
    // MCP picker IS visible
    expect(screen.getByRole("button", { name: /1 mcp/i })).toBeTruthy();
  });

  it("@ mention only works in new mode at text start", async () => {
    Object.defineProperty(window, "innerWidth", {
      value: 1024,
      writable: true,
    });
    render(Composer, { props: { mode: "new", onsubmit, ontargetchange } });
    await waitFor(() => {
      expect(screen.getByText("Sonnet 5.5")).toBeTruthy();
    });

    const input = screen.getByLabelText("Message") as HTMLTextAreaElement;

    // Type @ho -> should show mention
    await fireEvent.input(input, { target: { value: "@ho" } });
    const mention = screen.getByRole("listbox", { name: /delegate/i });
    expect(mention).toBeTruthy();
    expect(mention.textContent).toContain("@homelab-team");

    // Type @xyz -> no matches
    await fireEvent.input(input, { target: { value: "@xyz" } });
    await waitFor(() => {
      expect(screen.queryByRole("listbox")).toBeNull();
    });
  });

  it("@ mention not offered in chat mode", async () => {
    render(Composer, { props: { mode: "chat", onsubmit, ontargetchange } });
    await waitFor(() => {
      expect(screen.getByText("Sonnet 5.5")).toBeTruthy();
    });
    const input = screen.getByLabelText("Message") as HTMLTextAreaElement;
    await fireEvent.input(input, { target: { value: "@homelab" } });
    expect(screen.queryByRole("listbox")).toBeNull();
  });

  it("@ mention not offered mid-text", async () => {
    render(Composer, { props: { mode: "new", onsubmit, ontargetchange } });
    await waitFor(() => {
      expect(screen.getByText("Sonnet 5.5")).toBeTruthy();
    });
    const input = screen.getByLabelText("Message") as HTMLTextAreaElement;
    await fireEvent.input(input, { target: { value: "hello @homelab" } });
    expect(screen.queryByRole("listbox")).toBeNull();
  });

  it("attach is disabled when the deployment has no attachment storage", () => {
    render(Composer, {
      props: {
        mode: "new",
        onsubmit,
        ontargetchange,
        attachmentsAvailable: false,
      },
    });
    const btn = screen.getByRole("button", { name: /^attach/i });
    expect((btn as HTMLButtonElement).disabled).toBe(true);
    expect(btn.getAttribute("title")).toBe(
      "Attachments are unavailable on this deployment",
    );
  });

  it("disables attachment for a text-only picker target and a leading @agent", async () => {
    render(Composer, { props: { mode: "new", onsubmit, ontargetchange } });
    await screen.findByText("Sonnet 5.5");
    const attach = screen.getByRole<HTMLButtonElement>("button", {
      name: "Attach files",
    });
    expect(attach.disabled).toBe(false);
    const input = screen.getByLabelText("Message");
    await fireEvent.input(input, {
      target: { value: "@homelab-team check this" },
    });
    expect(attach.disabled).toBe(true);
    await fireEvent.input(input, { target: { value: "" } });
    expect(attach.disabled).toBe(false);

    await fireEvent.click(screen.getByRole("button", { name: /sonnet 5.5/i }));
    await fireEvent.click(
      screen.getByRole("menuitemradio", { name: /homelab-team/i }),
    );
    expect(attach.disabled).toBe(true);
    expect(attach.title).toBe("This target does not accept file attachments");
  });

  it("send is disabled when text is empty", async () => {
    render(Composer, { props: { mode: "new", onsubmit, ontargetchange } });
    await waitFor(() => {
      expect(screen.getByText("Sonnet 5.5")).toBeTruthy();
    });
    const sendBtn = screen.getByRole("button", { name: "Send" });
    expect((sendBtn as HTMLButtonElement).disabled).toBe(true);
  });

  it("Enter sends, Shift+Enter does not", async () => {
    render(Composer, { props: { mode: "new", onsubmit, ontargetchange } });
    await waitFor(() => {
      expect(screen.getByText("Sonnet 5.5")).toBeTruthy();
    });
    const input = screen.getByLabelText("Message") as HTMLTextAreaElement;

    // Type text
    await fireEvent.input(input, { target: { value: "hello" } });

    // Shift+Enter should not trigger submit
    await fireEvent.keyDown(input, { key: "Enter", shiftKey: true });
    expect(onsubmit).not.toHaveBeenCalled();

    // Enter should trigger submit
    await fireEvent.keyDown(input, { key: "Enter", shiftKey: false });
    expect(onsubmit).toHaveBeenCalledTimes(1);
    expect(lastSubmit?.text).toBe("hello");
  });

  it("IME composition suppresses send", async () => {
    render(Composer, { props: { mode: "new", onsubmit, ontargetchange } });
    await waitFor(() => {
      expect(screen.getByText("Sonnet 5.5")).toBeTruthy();
    });
    const input = screen.getByLabelText("Message") as HTMLTextAreaElement;
    await fireEvent.input(input, { target: { value: "nihao" } });

    // Start IME composition
    await fireEvent.compositionStart(input);
    // Enter during composition should NOT send
    await fireEvent.keyDown(input, { key: "Enter", shiftKey: false });
    expect(onsubmit).not.toHaveBeenCalled();

    // End composition, then Enter should send
    await fireEvent.compositionEnd(input);
    await fireEvent.keyDown(input, { key: "Enter", shiftKey: false });
    expect(onsubmit).toHaveBeenCalledTimes(1);
  });

  it("explains disabled voice buttons when speech is unconfigured", async () => {
    render(Composer, { props: { mode: "new", onsubmit, ontargetchange } });
    await waitFor(() => {
      expect(screen.getByText("Sonnet 5.5")).toBeTruthy();
    });
    const dictate = screen.getByRole("button", { name: "Dictate" });
    const voice = screen.getByRole("button", { name: "Voice mode" });
    expect((dictate as HTMLButtonElement).disabled).toBe(true);
    expect((voice as HTMLButtonElement).disabled).toBe(true);
    expect(dictate.getAttribute("title")).toBe("Dictation is not configured");
    expect(voice.getAttribute("title")).toContain("configured transcription");
  });

  it("shows why dictation is off while the speech server cannot be reached", async () => {
    const reason =
      "Speech is unavailable right now (the speech service could not be reached).";
    render(Composer, {
      props: {
        mode: "new",
        onsubmit,
        ontargetchange,
        voiceCaps: { ...NO_VOICE, transcriptionReason: reason },
      },
    });
    await screen.findByText("Sonnet 5.5");
    const dictate = screen.getByRole("button", { name: "Dictate" });
    expect((dictate as HTMLButtonElement).disabled).toBe(true);
    expect(dictate.getAttribute("title")).toBe(reason);
    expect(
      screen.getByRole("button", { name: "Voice mode" }).getAttribute("title"),
    ).toBe(reason);
  });

  it("enables microphone controls with transcription even without TTS", async () => {
    const supported = vi
      .spyOn(audio, "recordingSupported")
      .mockReturnValue(true);
    try {
      render(Composer, {
        props: {
          mode: "chat",
          onsubmit,
          voiceCaps: { ...NO_VOICE, transcription: true },
          onvoiceturn: vi.fn(),
        },
      });
      await screen.findByText("Sonnet 5.5");
      for (const name of ["Dictate", "Voice mode"]) {
        expect(
          (screen.getByRole("button", { name }) as HTMLButtonElement).disabled,
        ).toBe(false);
      }
    } finally {
      supported.mockRestore();
    }
  });

  it("disables all controls when disabled prop is true", async () => {
    render(Composer, {
      props: { mode: "chat", onsubmit, ontargetchange, disabled: true },
    });
    await waitFor(() => {
      expect(screen.getByText("Sonnet 5.5")).toBeTruthy();
    });
    expect(
      (screen.getByLabelText("Message") as HTMLTextAreaElement).disabled,
    ).toBe(true);
    expect(
      (screen.getByRole("button", { name: "Send" }) as HTMLButtonElement)
        .disabled,
    ).toBe(true);
  });
});

it("restores focus and puts the caret at the end after a failed submit", async () => {
  render(Composer, { mode: "new", onsubmit: async () => false });
  await screen.findByText("Sonnet 5.5");
  const box = screen.getByLabelText("Message") as HTMLTextAreaElement;
  await fireEvent.input(box, { target: { value: "draft text" } });
  box.setSelectionRange(2, 2);
  await fireEvent.click(screen.getByRole("button", { name: "Send" }));
  await waitFor(() => expect(document.activeElement).toBe(box));
  expect(box.value).toBe("draft text");
  expect(box.selectionStart).toBe(box.value.length);
  expect(box.selectionEnd).toBe(box.value.length);
});
