import { Code, ConnectError, createClient } from "@connectrpc/connect";
import { fireEvent, render, screen, waitFor } from "@testing-library/svelte";
import { expect, it, vi } from "vitest";
import { clients } from "#lib/api/clients.ts";
import { createMockTransport } from "#lib/mock/handlers.ts";
import { AgentService } from "#lib/gen/harness/v1/agent_pb.ts";
import { ChatService } from "#lib/gen/harness/v1/chat_pb.ts";
import { ProfileService } from "#lib/gen/harness/v1/profile_pb.ts";
import { goto } from "$app/navigation";
import Page from "./+page.svelte";

vi.mock("$app/state", () => ({
  page: { data: { config: { features: { attachments: true } } } },
}));
vi.mock("$app/navigation", () => ({ goto: vi.fn() }));

it("creates a chat and navigates to it immediately, handing the first message to ChatView", async () => {
  const transport = createMockTransport();
  vi.spyOn(clients, "agent", "get").mockReturnValue(
    createClient(AgentService, transport),
  );
  vi.spyOn(clients, "profile", "get").mockReturnValue(
    createClient(ProfileService, transport),
  );
  const chat = createClient(ChatService, transport);
  vi.spyOn(clients, "chat", "get").mockReturnValue(chat);
  const createCall = vi.spyOn(chat, "createChat");

  render(Page);
  await screen.findByText("Sonnet 5.5");
  const input = screen.getByLabelText("Message");
  await fireEvent.input(input, { target: { value: "hello world" } });
  await fireEvent.click(screen.getByRole("button", { name: "Send" }));

  // The chat is created exactly once.
  await waitFor(() => expect(createCall).toHaveBeenCalledTimes(1));

  // The page navigates to the new chat right after creation — no sendMessage
  // delay, so the transition feels immediate (T56).
  await waitFor(() => expect(vi.mocked(goto)).toHaveBeenCalledTimes(1));
  const gotoUrl = vi.mocked(goto).mock.calls[0][0] as string;
  expect(gotoUrl).toMatch(/^\/chat\/n\d+$/);

  vi.restoreAllMocks();
});

it("shows an error when createChat fails, without navigating away", async () => {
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

  render(Page);
  await screen.findByText("Sonnet 5.5");
  const input = screen.getByLabelText("Message");
  await fireEvent.input(input, { target: { value: "keep me" } });
  await fireEvent.click(screen.getByRole("button", { name: "Send" }));

  // The error is shown and the composer retains the message.
  const alert = await screen.findByRole("alert");
  expect(alert.textContent).toContain("backend unreachable");
  expect((input as HTMLTextAreaElement).value).toBe("keep me");

  // Navigation did NOT happen.
  expect(vi.mocked(goto)).not.toHaveBeenCalled();

  vi.restoreAllMocks();
});

it("creates a new chat on retry after a failed createChat attempt", async () => {
  const transport = createMockTransport();
  vi.spyOn(clients, "agent", "get").mockReturnValue(
    createClient(AgentService, transport),
  );
  vi.spyOn(clients, "profile", "get").mockReturnValue(
    createClient(ProfileService, transport),
  );
  const chat = createClient(ChatService, transport);
  vi.spyOn(clients, "chat", "get").mockReturnValue(chat);
  const createCall = vi
    .spyOn(chat, "createChat")
    .mockRejectedValueOnce(new ConnectError("timeout", Code.DeadlineExceeded));

  render(Page);
  await screen.findByText("Sonnet 5.5");
  const input = screen.getByLabelText("Message");
  await fireEvent.input(input, { target: { value: "try again" } });

  // First attempt fails — createChat is called, error shown.
  await fireEvent.click(screen.getByRole("button", { name: "Send" }));
  await screen.findByRole("alert");
  expect(createCall).toHaveBeenCalledTimes(1);
  expect((input as HTMLTextAreaElement).value).toBe("try again");

  // Second attempt: createChat mock has been consumed, so the real transport
  // (which succeeds) takes over. createChat is called a second time, and this
  // time we navigate to the new chat.
  await fireEvent.click(screen.getByRole("button", { name: "Send" }));
  await waitFor(() => expect(createCall).toHaveBeenCalledTimes(2));
  await waitFor(() => expect(vi.mocked(goto)).toHaveBeenCalledTimes(1));
  const gotoUrl = vi.mocked(goto).mock.calls[0][0] as string;
  expect(gotoUrl).toMatch(/^\/chat\/n\d+$/);

  vi.restoreAllMocks();
});
