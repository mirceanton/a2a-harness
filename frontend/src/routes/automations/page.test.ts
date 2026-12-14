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
import { clients } from "#lib/api/clients.ts";
import { createMockTransport } from "#lib/mock/handlers.ts";
import { AgentService } from "#lib/gen/harness/v1/agent_pb.ts";
import { AutomationService } from "#lib/gen/harness/v1/automation_pb.ts";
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
  if (webhook) {
    await fireEvent.click(screen.getByLabelText("Trigger"));
    await fireEvent.click(
      screen.getByRole("option", { name: "Webhook", selected: false }),
    );
  }
  await fireEvent.click(screen.getByLabelText("Target agent or team"));
  await fireEvent.click(
    screen.getByRole("option", { name: /● rca-agent/, selected: false }),
  );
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
      if (webhook) {
        expect(
          (screen.getByLabelText("Webhook secret") as HTMLInputElement).value,
        ).toMatch(/^whsec_/);
        await fireEvent.click(screen.getByRole("button", { name: "Close" }));
        await fireEvent.click(
          screen.getByRole("button", { name: "New webhook" }),
        );
        expect(screen.queryByLabelText("Webhook secret")).toBeNull();
      } else {
        expect(screen.queryByLabelText("Webhook secret")).toBeNull();
      }
    },
  );
  it.each(["Alertmanager triage", "Nightly cluster health"])(
    "edits %s",
    async (name) => {
      await start();
      await fireEvent.click(screen.getByRole("button", { name }));
      expect(
        (screen.getByLabelText("Trigger") as HTMLButtonElement).disabled,
      ).toBe(true);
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
  it("warns about and saves the auto-approve policy", async () => {
    await start();
    await fireEvent.click(
      screen.getByRole("button", { name: "Nightly cluster health" }),
    );
    expect(screen.queryByText(/without asking you/)).toBeNull();
    const radio = screen.getByRole("radio", { name: /^Auto-approve/ });
    await fireEvent.click(radio);
    expect(
      screen.getByText(/the agent may make changes without asking you/i),
    ).toBeTruthy();
    await fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(
        (
          screen.getByRole("radio", {
            name: /^Auto-approve/,
          }) as HTMLInputElement
        ).checked,
      ).toBe(true),
    );
    await fireEvent.click(
      screen.getByRole("button", { name: "Alertmanager triage" }),
    );
    expect(
      (
        screen.getByRole("radio", {
          name: /^Approval required/,
        }) as HTMLInputElement
      ).checked,
    ).toBe(true);
    expect(screen.queryByText(/without asking you/)).toBeNull();
  });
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
    const sample = JSON.parse(
      (screen.getByLabelText("Sample JSON") as HTMLTextAreaElement).value,
    );
    expect(sample.commonLabels.alertname).toBe("HighCPU");
    expect(sample.groupKey).toBeTruthy();
    expect(sample.receiver).toBeTruthy();
    expect(sample.alerts[0].startsAt).toBeTruthy();
    await fireEvent.click(screen.getByRole("button", { name: "Run test" }));
    expect(await screen.findByText(/Test run:/)).toBeTruthy();
  });
  it("shows failed run error and falls back to the automation name", async () => {
    await start();
    await fireEvent.click(
      screen.getByRole("button", { name: "RouterOS config backup" }),
    );
    expect(
      await screen.findByText(/RouterOS config backup.*Failed.*Backup failed/),
    ).toBeTruthy();
    expect(
      (screen.getByLabelText("Trigger") as HTMLButtonElement).disabled,
    ).toBe(true);
    await fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => {
      const row = screen
        .getByRole("button", { name: "RouterOS config backup" })
        .closest(".row") as HTMLElement;
      expect(within(row).getByText("Paused")).toBeTruthy();
    });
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
