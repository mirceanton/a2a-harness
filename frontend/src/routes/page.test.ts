import { createClient } from "@connectrpc/connect";
import { fireEvent, render, screen, waitFor } from "@testing-library/svelte";
import { expect, it, vi } from "vitest";
import { clients } from "#lib/api/clients.ts";
import { createMockTransport } from "#lib/mock/handlers.ts";
import { AgentService } from "#lib/gen/harness/v1/agent_pb.ts";
import { ChatService } from "#lib/gen/harness/v1/chat_pb.ts";
import { ProfileService } from "#lib/gen/harness/v1/profile_pb.ts";
import * as attachments from "#lib/chat/attachments.ts";
import Page from "./+page.svelte";

vi.mock("$app/state", () => ({
  page: { data: { config: { features: { attachments: true } } } },
}));
vi.mock("$app/navigation", () => ({ goto: vi.fn() }));

it("reuses the created chat after an upload failure on retry", async () => {
  const transport = createMockTransport();
  vi.spyOn(clients, "agent", "get").mockReturnValue(
    createClient(AgentService, transport),
  );
  vi.spyOn(clients, "profile", "get").mockReturnValue(
    createClient(ProfileService, transport),
  );
  const chat = createClient(ChatService, transport);
  vi.spyOn(clients, "chat", "get").mockReturnValue(chat);
  const create = vi.spyOn(chat, "createChat");
  const upload = vi
    .spyOn(attachments, "messageParts")
    .mockRejectedValueOnce(new Error("upload failed"))
    .mockResolvedValue([{ content: { case: "text", value: "draft" } }]);
  render(Page);
  await screen.findByText("Sonnet 5.5");
  const input = screen.getByLabelText("Message");
  await fireEvent.input(input, { target: { value: "draft" } });
  await fireEvent.click(screen.getByRole("button", { name: "Send" }));
  await screen.findByRole("alert");
  await fireEvent.click(screen.getByRole("button", { name: "Send" }));
  await waitFor(() => expect(upload).toHaveBeenCalledTimes(2));
  expect(create).toHaveBeenCalledTimes(1);
  expect(upload.mock.calls[0][0]).toBe(upload.mock.calls[1][0]);
  vi.restoreAllMocks();
});
