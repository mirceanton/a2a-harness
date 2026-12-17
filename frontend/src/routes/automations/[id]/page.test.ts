import { createClient } from "@connectrpc/connect";
import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/svelte";
import { goto } from "$app/navigation";
import { describe, expect, it, vi } from "vitest";
import Page from "./+page.svelte";
import { clients } from "#lib/api/clients.ts";
import { createMockTransport } from "#lib/mock/handlers.ts";
import { AutomationService } from "#lib/gen/harness/v1/automation_pb.ts";

const nav = vi.hoisted(() => ({ params: { id: "alert" } }));
vi.mock("$app/state", () => ({ page: nav }));
vi.mock("$app/navigation", () => ({ goto: vi.fn() }));

const transport = createMockTransport();
const client = createClient(AutomationService, transport);
vi.spyOn(clients, "automation", "get").mockReturnValue(client);

describe("automation detail", () => {
  it("shows the prompt, configuration and scoped run metrics", async () => {
    render(Page);
    await screen.findByRole("heading", { name: "Alertmanager triage" });
    expect(screen.getByText("Investigate the alert")).toBeTruthy();
    expect(screen.getByText("Approval required")).toBeTruthy();
    expect(
      (screen.getByLabelText("Webhook URL") as HTMLInputElement).value,
    ).toBe("/api/hooks/alert");
    expect(screen.getByText("Run metrics")).toBeTruthy();
    expect(screen.getByText("Total runs")).toBeTruthy();
    // Runs link into this automation's scope.
    const runLink = await screen.findByRole("link", {
      name: /Alertmanager triage.*Waiting/,
    });
    expect(runLink.getAttribute("href")).toMatch(
      /^\/automations\/alert\/runs\/run-/,
    );
  });

  it("pauses and resumes", async () => {
    render(Page);
    await screen.findByRole("button", { name: "Pause" });
    await fireEvent.click(screen.getByRole("button", { name: "Pause" }));
    expect(await screen.findByRole("button", { name: "Resume" })).toBeTruthy();
    await fireEvent.click(screen.getByRole("button", { name: "Resume" }));
    expect(await screen.findByRole("button", { name: "Pause" })).toBeTruthy();
  });

  it("rotates the webhook secret and shows it once", async () => {
    render(Page);
    await screen.findByRole("button", { name: "Rotate secret" });
    await fireEvent.click(
      screen.getByRole("button", { name: "Rotate secret" }),
    );
    const dialog = await screen.findByRole("dialog");
    await fireEvent.click(
      within(dialog).getByRole("button", { name: "Rotate secret" }),
    );
    const secret = await screen.findByLabelText("Webhook secret");
    expect((secret as HTMLInputElement).value).toMatch(/^whsec_/);
    await fireEvent.click(
      screen.getByRole("button", { name: "Dismiss secret" }),
    );
    expect(screen.queryByLabelText("Webhook secret")).toBeNull();
  });

  // Last: deleting the automation mutates the shared mock store.
  it("confirms deletion before removing the automation", async () => {
    render(Page);
    await screen.findByRole("button", { name: /Delete/ });
    await fireEvent.click(screen.getByRole("button", { name: /Delete/ }));
    const dialog = await screen.findByRole("dialog");
    await fireEvent.click(
      within(dialog).getByRole("button", { name: "Cancel" }),
    );
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(goto).not.toHaveBeenCalled();
    await fireEvent.click(screen.getByRole("button", { name: /Delete/ }));
    const again = await screen.findByRole("dialog");
    await fireEvent.click(
      within(again).getByRole("button", { name: "Delete" }),
    );
    await waitFor(() => expect(goto).toHaveBeenCalledWith("/automations"));
  });
});
