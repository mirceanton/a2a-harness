import { Code, ConnectError, createClient } from "@connectrpc/connect";
import { fireEvent, render, screen, waitFor } from "@testing-library/svelte";
import { beforeEach, expect, it, vi } from "vitest";
import { clients } from "#lib/api/clients.ts";
import { AgentService } from "#lib/gen/harness/v1/agent_pb.ts";
import { ChatService } from "#lib/gen/harness/v1/chat_pb.ts";
import { ProfileService } from "#lib/gen/harness/v1/profile_pb.ts";
import { createMockTransport } from "#lib/mock/handlers.ts";
import { setDraft, takeDraft } from "#lib/chat/draft.svelte.ts";
import { goto } from "$app/navigation";
import { create } from "@bufbuild/protobuf";
import {
  ModelTargetSchema,
  TargetSchema,
} from "#lib/gen/harness/v1/common_pb.ts";
import NewChat from "./+page.svelte";

const STORAGE_KEY = "a2a-harness:draft";

vi.mock("$app/state", () => ({
  page: { data: { config: { features: {} } } },
}));
vi.mock("$app/navigation", () => ({ goto: vi.fn() }));

function sampleDraft() {
  return {
    text: "hello",
    target: create(TargetSchema, {
      target: {
        case: "model",
        value: create(ModelTargetSchema, {
          modelId: "sonnet",
          mcpServerIds: [],
        }),
      },
    }),
    attachments: [],
  };
}

beforeEach(() => {
  sessionStorage.clear();
  // consume any module-level draft left from prior tests
  takeDraft();
  takeDraft(); // second call is a no-op — just ensure it's drained
  vi.clearAllMocks();
});

it("shows a creating-chat status, then navigates to the real chat", async () => {
  const transport = createMockTransport();
  vi.spyOn(clients, "agent", "get").mockReturnValue(
    createClient(AgentService, transport),
  );
  vi.spyOn(clients, "profile", "get").mockReturnValue(
    createClient(ProfileService, transport),
  );
  vi.spyOn(clients, "chat", "get").mockReturnValue(
    createClient(ChatService, transport),
  );

  setDraft(sampleDraft());
  render(NewChat);

  // The trampoline shows a loading status immediately — no network wait.
  expect(screen.getByRole("status").textContent).toContain("Creating chat");

  // It creates the chat and navigates to the real URL.
  await waitFor(() => expect(vi.mocked(goto)).toHaveBeenCalledTimes(1));
  const url = vi.mocked(goto).mock.calls[0][0] as string;
  expect(url).toMatch(/^\/chat\/n\d+$/);
  // replaceState so the real URL replaces the trampoline in history.
  expect(vi.mocked(goto).mock.calls[0][1]).toMatchObject({
    replaceState: true,
  });

  // The draft was re-set so ChatView can consume it.
  expect(takeDraft()).toMatchObject({ text: "hello" });
});

it("shows an error when createChat fails, with a retry button", async () => {
  const transport = createMockTransport();
  vi.spyOn(clients, "agent", "get").mockReturnValue(
    createClient(AgentService, transport),
  );
  vi.spyOn(clients, "profile", "get").mockReturnValue(
    createClient(ProfileService, transport),
  );
  const chat = createClient(ChatService, transport);
  vi.spyOn(clients, "chat", "get").mockReturnValue(chat);
  vi.spyOn(chat, "createChat").mockRejectedValueOnce(
    new ConnectError("backend unreachable", Code.Unavailable),
  );

  setDraft(sampleDraft());
  render(NewChat);

  // Error is shown with a descriptive message.
  const alert = await screen.findByRole("alert");
  expect(alert.textContent).toContain("backend unreachable");

  // The draft is preserved so retry can use it.
  const retry = screen.getByRole("button", { name: "Retry" });
  expect(retry).toBeTruthy();

  // Retry succeeds (mock consumed, real transport takes over).
  await fireEvent.click(retry);
  await waitFor(() => expect(vi.mocked(goto)).toHaveBeenCalledTimes(1));
  const url = vi.mocked(goto).mock.calls[0][0] as string;
  expect(url).toMatch(/^\/chat\/n\d+$/);
});

it("shows an error when no draft was stored (direct URL navigation)", async () => {
  // No draft set — simulates typing /chat/new in the address bar.
  render(NewChat);
  const alert = await screen.findByRole("alert");
  expect(alert.textContent).toContain("No message to send");
  expect(screen.getByText("Start a new chat")).toBeTruthy();
});

it("recovers the draft from sessionStorage after a simulated refresh", async () => {
  const transport = createMockTransport();
  vi.spyOn(clients, "agent", "get").mockReturnValue(
    createClient(AgentService, transport),
  );
  vi.spyOn(clients, "profile", "get").mockReturnValue(
    createClient(ProfileService, transport),
  );
  vi.spyOn(clients, "chat", "get").mockReturnValue(
    createClient(ChatService, transport),
  );

  // Simulate a refresh: only sessionStorage survives.  Write a plain
  // object for the target that recoverDraft can parse back.
  const raw = JSON.stringify({
    text: "hi from refresh",
    target: {
      target: { case: "model", value: { modelId: "m", mcpServerIds: [] } },
    },
  });
  sessionStorage.setItem(STORAGE_KEY, raw);

  render(NewChat);
  await waitFor(() => expect(vi.mocked(goto)).toHaveBeenCalledTimes(1));
  const url = vi.mocked(goto).mock.calls[0][0] as string;
  expect(url).toMatch(/^\/chat\/n\d+$/);
});
