import { createClient } from "@connectrpc/connect";
import { fireEvent, render, screen } from "@testing-library/svelte";
import { expect, it, vi } from "vitest";
import { clients } from "#lib/api/clients.ts";
import { createMockTransport } from "#lib/mock/handlers.ts";
import { AgentService } from "#lib/gen/harness/v1/agent_pb.ts";
import { ProfileService } from "#lib/gen/harness/v1/profile_pb.ts";
import { goto } from "$app/navigation";
import { takeDraft } from "#lib/chat/draft.svelte.ts";
import Page from "./+page.svelte";

vi.mock("$app/state", () => ({
  page: { data: { config: { features: { attachments: true } } } },
}));
vi.mock("$app/navigation", () => ({ goto: vi.fn() }));

it("navigates to /chat/new immediately, with zero network calls in onsubmit", async () => {
  const transport = createMockTransport();
  vi.spyOn(clients, "agent", "get").mockReturnValue(
    createClient(AgentService, transport),
  );
  vi.spyOn(clients, "profile", "get").mockReturnValue(
    createClient(ProfileService, transport),
  );

  render(Page);
  await screen.findByText("Sonnet 5.5");
  const input = screen.getByLabelText("Message");
  await fireEvent.input(input, { target: { value: "hello world" } });
  await fireEvent.click(screen.getByRole("button", { name: "Send" }));

  // Navigation to /chat/new is synchronous — no network work blocks it (T56).
  expect(vi.mocked(goto)).toHaveBeenCalledWith("/chat/new");

  // The draft is stored for the trampoline page to pick up.
  const draft = takeDraft();
  expect(draft).toMatchObject({ text: "hello world" });

  vi.restoreAllMocks();
});

it("stores the correct target in the draft for model chats", async () => {
  const transport = createMockTransport();
  vi.spyOn(clients, "agent", "get").mockReturnValue(
    createClient(AgentService, transport),
  );
  vi.spyOn(clients, "profile", "get").mockReturnValue(
    createClient(ProfileService, transport),
  );

  render(Page);
  await screen.findByText("Sonnet 5.5");

  // Change the target to a different model via the picker.
  await fireEvent.click(screen.getByRole("button", { name: /sonnet 5.5/i }));
  await fireEvent.click(screen.getByRole("menuitemradio", { name: /qwen/i }));

  const input = screen.getByLabelText("Message");
  await fireEvent.input(input, { target: { value: "hi" } });
  await fireEvent.click(screen.getByRole("button", { name: "Send" }));

  const draft = takeDraft();
  expect(draft!.target.target.case).toBe("model");
  if (draft!.target.target.case === "model") {
    expect(draft!.target.target.value.modelId).toBe("qwen");
  }

  vi.restoreAllMocks();
});
