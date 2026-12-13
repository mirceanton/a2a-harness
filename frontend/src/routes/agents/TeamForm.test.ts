import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/svelte";
import { createClient } from "@connectrpc/connect";
import { beforeEach, describe, expect, it, vi } from "vitest";
import TeamForm from "./TeamForm.svelte";
import { clients } from "#lib/api/clients.ts";
import { createMockTransport } from "#lib/mock/handlers.ts";
import { settleMockChange } from "#lib/mock/agents.ts";
import {
  AgentService,
  AgentSchema,
  type Agent,
} from "#lib/gen/harness/v1/agent_pb.ts";
import { AgentKind } from "#lib/gen/harness/v1/common_pb.ts";
import { create } from "@bufbuild/protobuf";
import { pollingConfig } from "./client";

const transport = createMockTransport();
vi.spyOn(clients, "agent", "get").mockReturnValue(
  createClient(AgentService, transport),
);

beforeEach(() => {
  pollingConfig.intervalMs = 5;
});

async function start(edit?: Agent) {
  render(TeamForm, { props: { edit } });
  await screen.findByRole("button", { name: "Open pull request" });
}

async function fill(name: string) {
  await fireEvent.input(screen.getByLabelText(/^Name/), {
    target: { value: name },
  });
  await fireEvent.input(
    screen.getByLabelText("Description, published in the team card"),
    { target: { value: "A test team." } },
  );
}

describe("TeamForm", () => {
  it("offers only specialized agents as members, one level deep", async () => {
    await start();
    const group = screen.getByRole("group", { name: "Team members" });
    expect(
      within(group).getByRole("checkbox", { name: /rca-agent/ }),
    ).toBeTruthy();
    expect(
      within(group).getByRole("checkbox", { name: /truenas-agent/ }),
    ).toBeTruthy();
    // Teams never appear as candidate members.
    expect(
      within(group).queryByRole("checkbox", { name: /homelab-team/ }),
    ).toBeNull();
    expect(
      within(group).queryByRole("checkbox", { name: /backup-team/ }),
    ).toBeNull();
    expect(
      screen.getByText(
        /Only specialized agents that are in Git can join a team/,
      ),
    ).toBeTruthy();
  });

  it("requires at least one member", async () => {
    await start();
    await fill("empty-team");
    await fireEvent.click(
      screen.getByRole("button", { name: "Open pull request" }),
    );
    expect(
      screen.getByText("Pick at least one agent for the team."),
    ).toBeTruthy();
  });

  it("previews and opens a PR with the chosen style and members", async () => {
    await start();
    await fill("media-team");
    await fireEvent.click(screen.getByRole("checkbox", { name: /rca-agent/ }));
    await fireEvent.click(
      screen.getByRole("checkbox", { name: /mikrotik-agent/ }),
    );
    await fireEvent.click(screen.getByLabelText(/Sequential/));
    await fireEvent.click(screen.getByRole("button", { name: "Preview YAML" }));
    const dialog = await screen.findByRole("dialog");
    expect(
      within(dialog).getByRole("button", {
        name: "teams/media-team/agent.yaml",
      }),
    ).toBeTruthy();
    // Member role descriptions and prompts ride along from Git.
    expect(
      within(dialog).getByRole("button", {
        name: "teams/media-team/templates.yaml",
      }),
    ).toBeTruthy();
    await fireEvent.click(
      within(dialog).getByRole("button", { name: "Close" }),
    );
    await fireEvent.click(
      screen.getByRole("button", { name: "Open pull request" }),
    );
    const done = await screen.findByRole("status");
    const link = within(done).getByRole("link", {
      name: /github\.com\/mirceanton\/home-ops-agents\/pull\//,
    }) as HTMLAnchorElement;
    const prNumber = link.href.split("/").pop()!;
    expect(done.textContent).toMatch(/Waiting for review, merge and Flux/);
    settleMockChange(`chg-${prNumber}`, "ready");
    await waitFor(() =>
      expect(done.textContent).toMatch(/Ready — Flux applied it/),
    );
  });

  it("prefills an edit from Git and explains the generated lead prompt", async () => {
    const edit = create(AgentSchema, {
      name: "backup-team",
      kind: AgentKind.TEAM,
      description: "Checks snapshots and replication.",
    });
    await start(edit);
    await waitFor(() =>
      expect(
        (
          screen.getByRole("checkbox", {
            name: /truenas-agent/,
          }) as HTMLInputElement
        ).checked,
      ).toBe(true),
    );
    expect(
      (
        screen.getByRole("checkbox", {
          name: /gitops-fixer/,
        }) as HTMLInputElement
      ).checked,
    ).toBe(true);
    expect(
      (screen.getByLabelText(/Sequential/) as HTMLInputElement).checked,
    ).toBe(true);
    expect(
      screen.getByText(/The lead prompt is generated from the members/),
    ).toBeTruthy();
    expect((screen.getByLabelText(/^Name/) as HTMLInputElement).disabled).toBe(
      true,
    );
  });
});
