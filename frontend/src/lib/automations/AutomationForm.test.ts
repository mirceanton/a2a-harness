import { createClient } from "@connectrpc/connect";
import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/svelte";
import { goto } from "$app/navigation";
import { beforeEach, describe, expect, it, vi } from "vitest";
import AutomationForm from "./AutomationForm.svelte";
import { clients } from "#lib/api/clients.ts";
import { createMockTransport } from "#lib/mock/handlers.ts";
import { AgentService } from "#lib/gen/harness/v1/agent_pb.ts";
import { AutomationService } from "#lib/gen/harness/v1/automation_pb.ts";

vi.mock("$app/navigation", () => ({ goto: vi.fn() }));

const transport = createMockTransport();
const agentClient = createClient(AgentService, transport);
const automationClient = createClient(AutomationService, transport);
vi.spyOn(clients, "agent", "get").mockReturnValue(agentClient);
vi.spyOn(clients, "automation", "get").mockReturnValue(automationClient);

/** Open a styled Select by its accessible name and click one option. */
async function choose(label: string, option: string | RegExp) {
  await fireEvent.click(screen.getByRole("button", { name: label }));
  await fireEvent.click(await screen.findByRole("option", { name: option }));
}

async function ready() {
  // Agents are loaded once the target picker lists them (open, check, close).
  await waitFor(async () => {
    const trigger = screen.getByRole("button", {
      name: "Target agent or team",
    });
    await fireEvent.click(trigger);
    const count = screen.queryAllByRole("option").length;
    await fireEvent.click(trigger);
    expect(count).toBeGreaterThan(0);
  });
}

async function fill(name: string, webhook = false) {
  await fireEvent.input(screen.getByLabelText("Name"), {
    target: { value: name },
  });
  if (webhook) await choose("Trigger", "Webhook");
  await choose("Target agent or team", /rca-agent/);
  await fireEvent.input(screen.getByLabelText(/Prompt template/), {
    target: { value: "Investigate" },
  });
}

beforeEach(() => vi.mocked(goto).mockClear());

describe("AutomationForm", () => {
  it("creates a schedule automation and navigates to its detail", async () => {
    render(AutomationForm);
    await ready();
    await fill("New schedule");
    await fireEvent.click(
      screen.getByRole("button", { name: "Create automation" }),
    );
    await waitFor(() =>
      expect(goto).toHaveBeenCalledWith(
        expect.stringMatching(/^\/automations\/new-/),
      ),
    );
    expect(screen.queryByLabelText("Webhook secret")).toBeNull();
  });

  it("creates a webhook automation and shows the secret once", async () => {
    render(AutomationForm);
    await ready();
    await fill("New webhook", true);
    await fireEvent.click(
      screen.getByRole("button", { name: "Create automation" }),
    );
    const secret = await screen.findByLabelText("Webhook secret");
    expect((secret as HTMLInputElement).value).toMatch(/^whsec_/);
    expect(goto).not.toHaveBeenCalled();
    expect(
      screen.getByRole("link", { name: /Continue to automation/ }),
    ).toBeTruthy();
    await fireEvent.click(
      screen.getByRole("button", { name: "Dismiss secret" }),
    );
    expect(screen.queryByLabelText("Webhook secret")).toBeNull();
  });

  it("edits an automation with an immutable trigger", async () => {
    const { automation } = await automationClient.getAutomation({
      automationId: "alert",
    });
    const update = vi.spyOn(automationClient, "updateAutomation");
    render(AutomationForm, { initial: automation });
    await ready();
    expect(
      (screen.getByRole("button", { name: "Trigger" }) as HTMLButtonElement)
        .disabled,
    ).toBe(true);
    await fireEvent.input(screen.getByLabelText(/Prompt template/), {
      target: { value: "Updated prompt" },
    });
    await fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => expect(update).toHaveBeenCalledTimes(1));
    expect(update.mock.calls[0][0].automation?.promptTemplate).toBe(
      "Updated prompt",
    );
    await waitFor(() =>
      expect(goto).toHaveBeenCalledWith("/automations/alert"),
    );
  });

  it("warns about auto-approve and saves the policy", async () => {
    const { automation } = await automationClient.getAutomation({
      automationId: "nightly",
    });
    render(AutomationForm, { initial: automation });
    await ready();
    expect(screen.queryByText(/without asking you/)).toBeNull();
    await fireEvent.click(screen.getByRole("radio", { name: /^Auto-approve/ }));
    expect(
      screen.getByText(/the agent may make changes without asking you/i),
    ).toBeTruthy();
    await fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => expect(goto).toHaveBeenCalled());
  });

  it("shows a rotated secret only until dismissed", async () => {
    const { automation } = await automationClient.getAutomation({
      automationId: "alert",
    });
    render(AutomationForm, { initial: automation });
    await ready();
    await fireEvent.click(
      screen.getByRole("button", { name: "Rotate secret" }),
    );
    const dialog = await screen.findByRole("dialog");
    await fireEvent.click(
      within(dialog).getByRole("button", { name: "Rotate secret" }),
    );
    expect(await screen.findByLabelText("Webhook secret")).toBeTruthy();
    await fireEvent.click(
      screen.getByRole("button", { name: "Dismiss secret" }),
    );
    expect(screen.queryByLabelText("Webhook secret")).toBeNull();
  });

  it("tests a webhook with the sample payload", async () => {
    const { automation } = await automationClient.getAutomation({
      automationId: "alert",
    });
    render(AutomationForm, { initial: automation });
    await ready();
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
});
