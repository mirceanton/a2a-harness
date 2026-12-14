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
import {
  type CreateChatResponse,
  CreateChatResponseSchema,
} from "#lib/gen/harness/v1/chat_pb.ts";
import NewChat from "./+page.svelte";

const STORAGE_KEY = "a2a-harness:draft";

vi.mock("$app/state", () => ({
  page: { data: { config: { features: {} } } },
}));
vi.mock("$app/navigation", () => ({ goto: vi.fn() }));

function sampleDraft(overrides?: { text?: string; attachments?: File[] }) {
  return {
    text: overrides?.text ?? "hello",
    target: create(TargetSchema, {
      target: {
        case: "model",
        value: create(ModelTargetSchema, {
          modelId: "sonnet",
          mcpServerIds: [],
        }),
      },
    }),
    attachments: overrides?.attachments ?? [],
  };
}

beforeEach(() => {
  sessionStorage.clear();
  // consume any module-level draft left from prior tests
  takeDraft();
  takeDraft(); // second call is a no-op — just ensure it's drained
  vi.clearAllMocks();
});

it("shows the submitted message while createChat is pending, then navigates", async () => {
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

  setDraft(sampleDraft({ text: "Why is the NAS slow tonight?" }));
  render(NewChat);

  // The submitted message is visible immediately — T56 requires it.
  expect(screen.getByText("Why is the NAS slow tonight?")).toBeTruthy();
  expect(screen.getByText("Creating chat…")).toBeTruthy();

  // It creates the chat and navigates to the real URL.
  await waitFor(() => expect(vi.mocked(goto)).toHaveBeenCalledTimes(1));
  const url = vi.mocked(goto).mock.calls[0][0] as string;
  expect(url).toMatch(/^\/chat\/n\d+$/);
  expect(vi.mocked(goto).mock.calls[0][1]).toMatchObject({
    replaceState: true,
  });

  // The draft was re-set so ChatView can consume it.
  expect(takeDraft()).toMatchObject({ text: "Why is the NAS slow tonight?" });
});

it("renders the message before createChat resolves (deferred promise)", async () => {
  // Prove the message is visible *while the network is still pending*.
  let resolveCreate: (v: CreateChatResponse) => void;
  const deferred = new Promise<CreateChatResponse>((resolve) => {
    resolveCreate = resolve;
  });

  const transport = createMockTransport();
  vi.spyOn(clients, "agent", "get").mockReturnValue(
    createClient(AgentService, transport),
  );
  vi.spyOn(clients, "profile", "get").mockReturnValue(
    createClient(ProfileService, transport),
  );
  const chat = createClient(ChatService, transport);
  vi.spyOn(clients, "chat", "get").mockReturnValue(chat);
  vi.spyOn(chat, "createChat").mockReturnValue(deferred);

  setDraft(sampleDraft({ text: "deferred message" }));
  render(NewChat);

  // Message is rendered BEFORE createChat resolves.
  expect(screen.getByText("deferred message")).toBeTruthy();
  expect(screen.getByText("Creating chat…")).toBeTruthy();

  // goto has NOT been called yet — proof we are before resolution.
  expect(vi.mocked(goto)).not.toHaveBeenCalled();

  // Resolve the promise.
  resolveCreate!(create(CreateChatResponseSchema, { chat: { id: "n42" } }));
  await waitFor(() => expect(vi.mocked(goto)).toHaveBeenCalledTimes(1));
  expect(vi.mocked(goto)).toHaveBeenCalledWith("/chat/n42", {
    replaceState: true,
  });
});

it("shows attachment file names while pending", async () => {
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

  setDraft(
    sampleDraft({
      text: "check attachments",
      attachments: [
        new File(["a"], "screenshot.png"),
        new File(["b"], "logs.txt"),
      ],
    }),
  );
  render(NewChat);

  expect(screen.getByText("check attachments")).toBeTruthy();
  expect(screen.getByText("screenshot.png")).toBeTruthy();
  expect(screen.getByText("logs.txt")).toBeTruthy();
});

it("warns when attachments were lost after a refresh", async () => {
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

  // Simulate a refresh: only sessionStorage survives.
  sessionStorage.setItem(
    STORAGE_KEY,
    JSON.stringify({
      text: "lost my files",
      target: {
        target: { case: "model", value: { modelId: "m", mcpServerIds: [] } },
      },
    }),
  );

  render(NewChat);

  // The message is shown but the attachment-loss warning is present.
  expect(screen.getByText("lost my files")).toBeTruthy();
  const warn = screen.getByRole("alert");
  expect(warn.textContent).toContain("Attachments were lost");
  expect(warn.textContent).toContain("will not be sent");
});

it("shows an error when createChat fails, with retry", async () => {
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

  setDraft(sampleDraft({ text: "keep me on error" }));
  render(NewChat);

  const alert = await screen.findByRole("alert");
  expect(alert.textContent).toContain("backend unreachable");

  const retry = screen.getByRole("button", { name: "Retry" });
  expect(retry).toBeTruthy();

  // Retry succeeds (mock consumed, real transport takes over).
  await fireEvent.click(retry);
  await waitFor(() => expect(vi.mocked(goto)).toHaveBeenCalledTimes(1));
});

it("shows an error when no draft was stored (direct URL navigation)", async () => {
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

  sessionStorage.setItem(
    STORAGE_KEY,
    JSON.stringify({
      text: "hi from refresh",
      target: {
        target: { case: "model", value: { modelId: "m", mcpServerIds: [] } },
      },
    }),
  );

  render(NewChat);
  await waitFor(() => expect(vi.mocked(goto)).toHaveBeenCalledTimes(1));
  const url = vi.mocked(goto).mock.calls[0][0] as string;
  expect(url).toMatch(/^\/chat\/n\d+$/);
});

it("shows an error when goto is rejected after successful createChat", async () => {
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
  vi.mocked(goto).mockRejectedValueOnce(new Error("navigation aborted"));

  setDraft(sampleDraft({ text: "created but stuck" }));
  render(NewChat);

  // The chat was created, but navigation failed — an error is shown.
  const alert = await screen.findByRole("alert");
  expect(alert.textContent).toContain("couldn't open it");
  expect(alert.textContent).toContain("navigation aborted");
});
