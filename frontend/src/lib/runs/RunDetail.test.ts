import { create } from "@bufbuild/protobuf";
import { createClient } from "@connectrpc/connect";
import { fireEvent, render, screen, within } from "@testing-library/svelte";
import { goto } from "$app/navigation";
import { describe, expect, it, vi } from "vitest";
import RunDetail from "./RunDetail.svelte";
import { clients } from "#lib/api/clients.ts";
import { createMockTransport } from "#lib/mock/handlers.ts";
import { addRunChat } from "#lib/mock/chat-fixtures.ts";
import { RUNS } from "#lib/mock/runs.ts";
import { ChatService } from "#lib/gen/harness/v1/chat_pb.ts";
import { InboxService } from "#lib/gen/harness/v1/inbox_pb.ts";
import { AutomationService } from "#lib/gen/harness/v1/automation_pb.ts";
import { RunSchema, TaskState } from "#lib/gen/harness/v1/common_pb.ts";

vi.mock("$app/navigation", () => ({ goto: vi.fn() }));

// jsdom does not implement HTMLDialogElement.showModal; emulate the basics.
if (!HTMLDialogElement.prototype.showModal) {
  HTMLDialogElement.prototype.showModal = function () {
    this.open = true;
  };
  HTMLDialogElement.prototype.close = function () {
    this.open = false;
    this.dispatchEvent(new Event("close"));
  };
}

const transport = createMockTransport();
vi.spyOn(clients, "chat", "get").mockReturnValue(
  createClient(ChatService, transport),
);
vi.spyOn(clients, "inbox", "get").mockReturnValue(
  createClient(InboxService, transport),
);
const automationClient = createClient(AutomationService, transport);
vi.spyOn(clients, "automation", "get").mockReturnValue(automationClient);

const failed = RUNS.find((r) => r.id === "run-backup-1")!;
const waiting = RUNS.find((r) => r.id === "run-alert-0")!;

describe("RunDetail", () => {
  it("shows summary, error, activity and a read-only transcript", async () => {
    render(RunDetail, {
      run: failed,
      backHref: "/runs",
      backTitle: "Run history",
    });
    expect(
      (await screen.findAllByText(/The RouterOS API did not respond/)).length,
    ).toBeGreaterThan(0);
    expect(
      screen.getByText("RouterOS API unreachable: connection timed out"),
    ).toBeTruthy();
    expect(screen.getByText("Tool call · export_config")).toBeTruthy();
    expect(screen.getByText("Run failed")).toBeTruthy();
    expect(screen.getByText("Read-only")).toBeTruthy();
    expect(screen.getByText("Automation prompt")).toBeTruthy();
    expect(screen.queryByRole("button", { name: /Send/ })).toBeNull();
    expect(
      screen
        .getByRole("link", { name: /Back to Run history/ })
        .getAttribute("href"),
    ).toBe("/runs");
  });

  it("retries a failed run without confirmation when no tools look mutating", async () => {
    const test = vi.spyOn(automationClient, "testAutomation");
    render(RunDetail, {
      run: failed,
      backHref: "/runs",
      backTitle: "Run history",
    });
    await screen.findAllByText(/The RouterOS API did not respond/);
    await fireEvent.click(screen.getByRole("button", { name: "Retry run" }));
    expect(test).toHaveBeenCalledWith(
      expect.objectContaining({ automationId: "backup" }),
    );
    await vi.waitFor(() =>
      expect(goto).toHaveBeenCalledWith(
        expect.stringMatching(/^\/runs\/run-test-/),
      ),
    );
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("links a waiting run to the Inbox for review", async () => {
    render(RunDetail, {
      run: waiting,
      backHref: "/inbox",
      backTitle: "Inbox",
      base: "inbox/runs",
    });
    const review = await screen.findByRole("link", {
      name: /Review request in Inbox/,
    });
    expect(review.getAttribute("href")).toBe("/inbox");
    expect(screen.queryByRole("button", { name: "Retry run" })).toBeNull();
  });

  it("confirms retry when the previous run called mutating tools", async () => {
    addRunChat({
      id: "rc-mutating",
      automationId: "alert",
      title: "Mutating run",
      agentName: "homelab-team",
      prompt: "Restart the collector",
      tool: {
        server: "kubernetes",
        name: "restart_pod",
        args: "pod=collector-0",
        result: "Restarted",
      },
      answer: "The collector was restarted.",
      state: TaskState.FAILED,
      startSeconds: Math.floor(Date.now() / 1000) - 3600,
    });
    const run = create(RunSchema, {
      id: "run-mutating",
      automationId: "alert",
      chatId: "rc-mutating",
      title: "Mutating run",
      state: TaskState.FAILED,
      error: "boom",
      startedAt: {
        seconds: BigInt(Math.floor(Date.now() / 1000) - 3600),
        nanos: 0,
      },
      activeSeconds: 10n,
    });
    const test = vi.spyOn(automationClient, "testAutomation");
    render(RunDetail, {
      run,
      backHref: "/runs",
      backTitle: "Run history",
    });
    await screen.findAllByText("The collector was restarted.");
    await fireEvent.click(screen.getByRole("button", { name: "Retry run" }));
    const dialog = await screen.findByRole("dialog", {
      name: "Retry this run?",
    });
    expect(within(dialog).getByText(/restart_pod/)).toBeTruthy();
    expect(test).not.toHaveBeenCalled();
    await fireEvent.click(
      within(dialog).getByRole("button", { name: "Cancel" }),
    );
    expect(screen.queryByRole("dialog")).toBeNull();
    await fireEvent.click(screen.getByRole("button", { name: "Retry run" }));
    const again = await screen.findByRole("dialog", {
      name: "Retry this run?",
    });
    await fireEvent.click(
      within(again).getByRole("button", { name: "Retry run" }),
    );
    expect(test).toHaveBeenCalledWith(
      expect.objectContaining({ automationId: "alert" }),
    );
    await vi.waitFor(() =>
      expect(goto).toHaveBeenCalledWith(
        expect.stringMatching(/^\/runs\/run-test-/),
      ),
    );
  });
});
