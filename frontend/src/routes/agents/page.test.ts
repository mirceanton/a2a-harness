import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/svelte";
import { Code, createClient, createRouterTransport } from "@connectrpc/connect";
import { beforeEach, describe, expect, it, vi } from "vitest";
import Page from "./+page.svelte";
import { clients } from "#lib/api/clients.ts";
import { createMockTransport } from "#lib/mock/handlers.ts";
import { settleMockChange } from "#lib/mock/agents.ts";
import {
  AgentService,
  AgentChangeSpecSchema,
  AgentDefinitionSchema,
  ChangeOperation,
} from "#lib/gen/harness/v1/agent_pb.ts";
import { AgentKind } from "#lib/gen/harness/v1/common_pb.ts";
import { ProfileService } from "#lib/gen/harness/v1/profile_pb.ts";
import { create } from "@bufbuild/protobuf";
import { pollingConfig } from "./client";

const transport = createMockTransport();
vi.spyOn(clients, "agent", "get").mockReturnValue(
  createClient(AgentService, transport),
);
vi.spyOn(clients, "profile", "get").mockReturnValue(
  createClient(ProfileService, transport),
);

beforeEach(() => {
  pollingConfig.intervalMs = 5;
});

/** The card article for one catalogue entry. */
function card(name: string): HTMLElement {
  const heading = screen.getByRole("heading", { name, level: 3 });
  return heading.closest("article")!;
}

describe("Agents page", () => {
  it("lists teams first, with rollout states and PR links", async () => {
    render(Page);
    await screen.findByRole("heading", { name: "homelab-team", level: 3 });
    const sections = screen
      .getAllByRole("region")
      .map((s) => s.getAttribute("aria-label"));
    expect(sections.indexOf("Teams")).toBeLessThan(
      sections.indexOf("Specialized agents"),
    );
    // The sample pending team: PR open, link to the PR, tooltip message.
    const backup = card("backup-team");
    expect(within(backup).getByText("PR #142 open")).toBeTruthy();
    expect(
      within(backup).getByRole("link", { name: "View pull request" }),
    ).toHaveProperty(
      "href",
      "https://github.com/mirceanton/home-ops-agents/pull/142",
    );
    expect(within(backup).getByTitle(/waiting for review/)).toBeTruthy();
    // Ready and Waiting badges on the specialized agents.
    expect(within(card("rca-agent")).getByText("Ready")).toBeTruthy();
    expect(within(card("gitops-fixer")).getByText("Waiting")).toBeTruthy();
    expect(within(card("rca-agent")).getByText("kubernetes")).toBeTruthy();
    expect(
      within(card("rca-agent")).getByText("Member of homelab-team"),
    ).toBeTruthy();
  });

  it("gates Edit/Delete on admin and app-managed, and blocks deleting members", async () => {
    render(Page);
    await screen.findByRole("heading", { name: "homelab-team", level: 3 });
    // App-managed team: both actions available.
    const team = card("homelab-team");
    expect(
      (within(team).getByRole("button", { name: "Edit" }) as HTMLButtonElement)
        .disabled,
    ).toBe(false);
    expect(
      (
        within(team).getByRole("button", {
          name: "Delete",
        }) as HTMLButtonElement
      ).disabled,
    ).toBe(false);
    // Hand-written agent: read-only in the app, tooltip says why.
    const fixer = card("gitops-fixer");
    expect(within(fixer).queryByRole("button", { name: "Edit" })).toBeNull();
    expect(within(fixer).queryByRole("button", { name: "Delete" })).toBeNull();
    const note = within(fixer).getByText("Managed in Git");
    expect(note.title).toMatch(/read-only in the app/);
    // A member agent cannot be deleted while a team lists it.
    const rcaDelete = within(card("rca-agent")).getByRole("button", {
      name: "Delete",
    }) as HTMLButtonElement;
    expect(rcaDelete.disabled).toBe(true);
    expect(rcaDelete.parentElement?.title).toMatch(
      /Remove it from homelab-team first/,
    );
  });

  it("keeps Edit/Delete off while a change for the agent is in flight", async () => {
    render(Page);
    await screen.findByRole("heading", { name: "backup-team", level: 3 });
    const backup = card("backup-team");
    for (const name of ["Edit", "Delete"]) {
      const button = within(backup).getByRole("button", {
        name,
      }) as HTMLButtonElement;
      expect(button.disabled).toBe(true);
      expect(button.parentElement?.title).toMatch(/already in flight/);
    }
  });

  it("replaces Edit/Delete with a note for non-admins", async () => {
    const anon = createRouterTransport((router) => {
      router.service(ProfileService, {
        getProfile: () => ({
          displayName: "Guest",
          username: "guest",
          isAdmin: false,
        }),
      });
    });
    const spy = vi
      .spyOn(clients, "profile", "get")
      .mockReturnValue(createClient(ProfileService, anon));
    render(Page);
    await screen.findByRole("heading", { name: "homelab-team", level: 3 });
    expect(screen.queryAllByRole("button", { name: "Edit" })).toHaveLength(0);
    expect(screen.queryAllByRole("button", { name: "Delete" })).toHaveLength(0);
    const notes = screen.getAllByText("Only admins can edit");
    expect(notes.length).toBeGreaterThan(0);
    for (const note of notes) expect(note.title).toMatch(/Only admins/);
    spy.mockRestore();
    vi.spyOn(clients, "profile", "get").mockReturnValue(
      createClient(ProfileService, transport),
    );
  });

  it("polls a pending change through merged to ready", async () => {
    // Open a create PR directly against the mock backend, then watch the card.
    const spec = create(AgentChangeSpecSchema, {
      operation: ChangeOperation.CREATE,
      definition: create(AgentDefinitionSchema, {
        name: "poll-agent",
        kind: AgentKind.AGENT,
        description: "Polls the change state.",
        instructions: "Watch the rollout.",
        modelId: "sonnet",
      }),
    });
    const preview = await clients.agent.previewAgentChange({ change: spec });
    const { change } = await clients.agent.openAgentChange({
      change: spec,
      previewToken: preview.previewToken,
    });
    render(Page);
    await screen.findByRole("heading", { name: "poll-agent", level: 3 });
    expect(within(card("poll-agent")).getByText(/PR #\d+ open/)).toBeTruthy();
    settleMockChange(change!.id, "merged");
    await waitFor(() =>
      expect(
        within(card("poll-agent")).getByText("Merged · waiting for Flux"),
      ).toBeTruthy(),
    );
    settleMockChange(change!.id, "ready");
    await waitFor(() =>
      expect(within(card("poll-agent")).getByText("Ready")).toBeTruthy(),
    );
  });

  it("refuses a model outside the allowlist before any write", async () => {
    // Mirrors the server: model_id maps a model.<id> role, so it must come
    // from the picker's list (T28 hardening).
    const spec = create(AgentChangeSpecSchema, {
      operation: ChangeOperation.CREATE,
      definition: create(AgentDefinitionSchema, {
        name: "rogue-model",
        kind: AgentKind.AGENT,
        description: "Picks a model nobody offered.",
        instructions: "i",
        modelId: "not-offered",
      }),
    });
    await expect(
      clients.agent.previewAgentChange({ change: spec }),
    ).rejects.toMatchObject({ code: Code.InvalidArgument });
  });

  it("deletes through a confirmed pull request and tracks it", async () => {
    render(Page);
    await screen.findByRole("heading", { name: "homelab-team", level: 3 });
    await fireEvent.click(
      within(card("homelab-team")).getByRole("button", { name: "Delete" }),
    );
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText(/teams\/homelab-team\//)).toBeTruthy();
    await fireEvent.click(
      within(dialog).getByRole("button", { name: "Delete via pull request" }),
    );
    const banner = await screen.findByRole("status");
    const prLink = within(banner).getByRole("link") as HTMLAnchorElement;
    const prNumber = prLink.textContent!.replace("#", "");
    expect(banner.textContent).toMatch(/opened to delete homelab-team/);
    // The card switches to PR open while the delete rolls out.
    await waitFor(() =>
      expect(
        within(card("homelab-team")).getByText(`PR #${prNumber} open`),
      ).toBeTruthy(),
    );
    settleMockChange(`chg-${prNumber}`, "ready");
    await waitFor(() =>
      expect(
        screen.queryByRole("heading", { name: "homelab-team", level: 3 }),
      ).toBeNull(),
    );
  });
});
