import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/svelte";
import { createClient } from "@connectrpc/connect";
import { describe, expect, it, vi } from "vitest";
import Page from "./+page.svelte";
import { clients } from "$lib/api/clients";
import { createMockTransport } from "$lib/mock/handlers";
import { AgentService } from "$lib/gen/harness/v1/agent_pb";
import { AutomationService } from "$lib/gen/harness/v1/automation_pb";
const transport = createMockTransport();
vi.spyOn(clients, "agent", "get").mockReturnValue(
  createClient(AgentService, transport),
);
vi.spyOn(clients, "automation", "get").mockReturnValue(
  createClient(AutomationService, transport),
);
async function start() {
  render(Page);
  await screen.findByRole("button", { name: "Alertmanager triage" });
}
async function fillNew(name: string, webhook = false) {
  await fireEvent.click(screen.getByRole("button", { name: "New automation" }));
  await fireEvent.input(screen.getByLabelText("Name"), {
    target: { value: name },
  });
  if (webhook)
    await fireEvent.change(screen.getByLabelText("Trigger"), {
      target: { value: "webhook" },
    });
  await fireEvent.change(screen.getByLabelText("Target agent or team"), {
    target: { value: "rca-agent" },
  });
  await fireEvent.input(screen.getByLabelText("Prompt template"), {
    target: { value: "Investigate" },
  });
  await fireEvent.click(screen.getByRole("button", { name: "Save" }));
  await screen.findByRole("button", { name });
}
describe("automations", () => {
  it.each([false, true])(
    "creates an automation (webhook=%s)",
    async (webhook) => {
      await start();
      await fillNew(webhook ? "New webhook" : "New schedule", webhook);
      expect(screen.getByText("Recent runs")).toBeTruthy();
    },
  );
  it.each(["Alertmanager triage", "Nightly cluster health"])(
    "edits %s",
    async (name) => {
      await start();
      await fireEvent.click(screen.getByRole("button", { name }));
      await fireEvent.input(screen.getByLabelText("Prompt template"), {
        target: { value: "Updated prompt" },
      });
      await fireEvent.click(screen.getByRole("button", { name: "Save" }));
      await waitFor(() =>
        expect(
          (screen.getByLabelText("Prompt template") as HTMLTextAreaElement)
            .value,
        ).toBe("Updated prompt"),
      );
    },
  );
  it("shows rotated secret only until dismissed", async () => {
    vi.spyOn(window, "confirm").mockReturnValue(true);
    await start();
    await fireEvent.click(
      screen.getByRole("button", { name: "Alertmanager triage" }),
    );
    await fireEvent.click(
      screen.getByRole("button", { name: "Rotate secret" }),
    );
    expect(await screen.findByLabelText("Webhook secret")).toBeTruthy();
    await fireEvent.click(
      screen.getByRole("button", { name: "Dismiss secret" }),
    );
    expect(screen.queryByLabelText("Webhook secret")).toBeNull();
  });
  it("tests a webhook with sample payload", async () => {
    await start();
    await fireEvent.click(
      screen.getByRole("button", { name: "Alertmanager triage" }),
    );
    expect(
      (screen.getByLabelText("Sample JSON") as HTMLTextAreaElement).value,
    ).toContain("HighCPU");
    await fireEvent.click(screen.getByRole("button", { name: "Run test" }));
    expect(await screen.findByText(/Test run:/)).toBeTruthy();
  });
  it("pauses and resumes, and confirms deletion", async () => {
    await start();
    const row = screen
      .getByRole("button", { name: "Nightly cluster health" })
      .closest(".row") as HTMLElement;
    await fireEvent.click(within(row).getByRole("button", { name: "Pause" }));
    await waitFor(() =>
      expect(within(row).getByRole("button", { name: "Resume" })).toBeTruthy(),
    );
    await fireEvent.click(within(row).getByRole("button", { name: "Resume" }));
    const confirm = vi.spyOn(window, "confirm").mockReturnValue(false);
    await fireEvent.click(within(row).getByRole("button", { name: "Delete" }));
    expect(
      screen.getByRole("button", { name: "Nightly cluster health" }),
    ).toBeTruthy();
    confirm.mockReturnValue(true);
    await fireEvent.click(within(row).getByRole("button", { name: "Delete" }));
    await waitFor(() =>
      expect(
        screen.queryByRole("button", { name: "Nightly cluster health" }),
      ).toBeNull(),
    );
  });
});
