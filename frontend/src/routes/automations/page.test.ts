import { createClient } from "@connectrpc/connect";
import { render, screen, within } from "@testing-library/svelte";
import { describe, expect, it, vi } from "vitest";
import Page from "./+page.svelte";
import { clients } from "#lib/api/clients.ts";
import { createMockTransport } from "#lib/mock/handlers.ts";
import { AutomationService } from "#lib/gen/harness/v1/automation_pb.ts";

const transport = createMockTransport();
vi.spyOn(clients, "automation", "get").mockReturnValue(
  createClient(AutomationService, transport),
);

describe("automations list", () => {
  it("lists automations as rows linking to their detail", async () => {
    render(Page);
    const alert = await screen.findByRole("link", {
      name: /Alertmanager triage/,
    });
    expect(alert.getAttribute("href")).toBe("/automations/alert");
    expect(within(alert).getByText(/Webhook/)).toBeTruthy();
    const backup = screen.getByRole("link", { name: /RouterOS config backup/ });
    expect(within(backup).getByText("Paused")).toBeTruthy();
    const nightly = screen.getByRole("link", {
      name: /Nightly cluster health/,
    });
    expect(within(nightly).getByText("Active")).toBeTruthy();
    expect(within(nightly).getByText(/Every day at 06:00 · UTC/)).toBeTruthy();
  });

  it("offers run history and new automation in the heading", async () => {
    render(Page);
    await screen.findByRole("link", { name: /Alertmanager triage/ });
    expect(
      screen.getByRole("link", { name: /Run history/ }).getAttribute("href"),
    ).toBe("/runs");
    expect(
      screen.getByRole("link", { name: /New automation/ }).getAttribute("href"),
    ).toBe("/automations/new");
  });
});
