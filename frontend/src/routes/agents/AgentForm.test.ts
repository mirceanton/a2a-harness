import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/svelte";
import { createClient } from "@connectrpc/connect";
import { beforeEach, describe, expect, it, vi } from "vitest";
import AgentForm from "./AgentForm.svelte";
import { clients } from "#lib/api/clients.ts";
import { createMockTransport } from "#lib/mock/handlers.ts";
import { settleMockChange } from "#lib/mock/agents.ts";
import {
  AgentService,
  AgentSchema,
  PreviewAgentChangeResponseSchema,
  ValidationMessageSchema,
  type Agent,
} from "#lib/gen/harness/v1/agent_pb.ts";
import { AgentKind } from "#lib/gen/harness/v1/common_pb.ts";
import { create } from "@bufbuild/protobuf";
import { agentsApi, pollingConfig } from "./client";

const transport = createMockTransport();
vi.spyOn(clients, "agent", "get").mockReturnValue(
  createClient(AgentService, transport),
);

beforeEach(() => {
  pollingConfig.intervalMs = 5;
  vi.restoreAllMocks();
  vi.spyOn(clients, "agent", "get").mockReturnValue(
    createClient(AgentService, transport),
  );
});

async function start(edit?: Agent) {
  render(AgentForm, { props: { edit } });
  // The catalog loads before the form renders.
  await screen.findByRole("button", { name: "Open pull request" });
}

async function fill(name: string) {
  await fireEvent.input(screen.getByLabelText(/^Name/), {
    target: { value: name },
  });
  await fireEvent.input(
    screen.getByLabelText("Description, published in the agent card"),
    { target: { value: "A test agent." } },
  );
  await fireEvent.input(screen.getByLabelText("Instructions"), {
    target: { value: "Do the test thing." },
  });
}

describe("AgentForm", () => {
  it("validates the DNS name and required fields inline", async () => {
    await start();
    await fireEvent.click(
      screen.getByRole("button", { name: "Open pull request" }),
    );
    expect(screen.getByText("Name is required.")).toBeTruthy();
    expect(screen.getByText(/Description is required/)).toBeTruthy();
    expect(screen.getByText(/Instructions are required/)).toBeTruthy();
    await fireEvent.input(screen.getByLabelText(/^Name/), {
      target: { value: "Not A DNS Label" },
    });
    await fireEvent.click(
      screen.getByRole("button", { name: "Open pull request" }),
    );
    expect(screen.getByText(/Use a DNS label/)).toBeTruthy();
  });

  it("selects tools per server and toggles per-tool approval", async () => {
    await start();
    const kubernetes = screen.getByRole("checkbox", { name: /kubernetes/ });
    expect(screen.getAllByText("Not used").length).toBe(8);
    await fireEvent.click(kubernetes);
    expect(screen.getByText("6 of 6 tools")).toBeTruthy();
    // Catalog defaults: mutating tools start gated.
    const restartApproval = screen.getByRole("button", {
      name: "Require approval for rollout_restart",
    });
    expect(restartApproval.getAttribute("aria-pressed")).toBe("true");
    await fireEvent.click(restartApproval);
    expect(restartApproval.getAttribute("aria-pressed")).toBe("false");
    // Deselecting a tool drops it from the selection.
    await fireEvent.click(screen.getByRole("button", { name: "get_pods" }));
    expect(screen.getByText("5 of 6 tools")).toBeTruthy();
    // Deselecting every tool marks the server Not used again.
    for (const tool of [
      "get_events",
      "get_logs",
      "describe",
      "rollout_restart",
      "delete_pod",
    ])
      await fireEvent.click(screen.getByRole("button", { name: tool }));
    expect(screen.getAllByText("Not used").length).toBe(8);
  });

  it("only offers credentials that already exist in Git", async () => {
    await start();
    await fireEvent.click(screen.getByRole("button", { name: "Credentials" }));
    const options = screen
      .getAllByRole("option")
      .map((o) => o.textContent?.trim());
    expect(options).toContain("homelab-gitops-app");
    expect(options).toContain("agent-truenas-readonly");
    expect(screen.getByText(/New secrets go in with SOPS/)).toBeTruthy();
  });

  it("previews the generated bundle as a read-only file tree", async () => {
    await start();
    await fill("preview-agent");
    await fireEvent.click(screen.getByRole("button", { name: "Preview YAML" }));
    const dialog = await screen.findByRole("dialog");
    expect(
      within(dialog).getByRole("button", {
        name: "agents/preview-agent/agent.yaml",
      }),
    ).toBeTruthy();
    expect(
      within(dialog).getByRole("button", {
        name: "agents/preview-agent/kustomization.yaml",
      }),
    ).toBeTruthy();
    expect(within(dialog).getByText(/kind: Agent/)).toBeTruthy();
    expect(within(dialog).getByRole("button", { name: "Copy" })).toBeTruthy();
    await fireEvent.click(
      within(dialog).getByRole("button", { name: "Close" }),
    );
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("opens a PR, shows the link and polls the pending state to ready", async () => {
    await start();
    await fill("pr-agent");
    await fireEvent.click(
      screen.getByRole("button", { name: "Open pull request" }),
    );
    const done = await screen.findByRole("status");
    const link = within(done).getByRole("link", {
      name: /github\.com\/mirceanton\/home-ops-agents\/pull\//,
    }) as HTMLAnchorElement;
    const prNumber = link.href.split("/").pop()!;
    expect(done.textContent).toMatch(/Waiting for review, merge and Flux/);
    settleMockChange(`chg-${prNumber}`, "merged");
    await waitFor(() =>
      expect(done.textContent).toMatch(/Merged — waiting for Flux/),
    );
    settleMockChange(`chg-${prNumber}`, "ready");
    await waitFor(() =>
      expect(done.textContent).toMatch(/Ready — Flux applied it/),
    );
    expect(within(done).getByRole("link", { name: "Start chat" })).toBeTruthy();
  });

  it("blocks Open when the preview reports an ERROR", async () => {
    await start();
    await fill("error-agent");
    vi.spyOn(agentsApi, "preview").mockResolvedValue(
      create(PreviewAgentChangeResponseSchema, {
        files: [],
        previewToken: "t",
        messages: [
          create(ValidationMessageSchema, {
            severity: "ERROR",
            file: "agents/error-agent/agent.yaml",
            message: "something is wrong",
          }),
        ],
        deletedPaths: [],
      }),
    );
    await fireEvent.click(
      screen.getByRole("button", { name: "Open pull request" }),
    );
    expect(await screen.findByText(/Fix the errors below/)).toBeTruthy();
    expect(screen.getByText("something is wrong")).toBeTruthy();
    expect(
      (
        screen.getByRole("button", {
          name: "Open pull request",
        }) as HTMLButtonElement
      ).disabled,
    ).toBe(true);
  });

  it("prefills an edit from GetAgentDefinition", async () => {
    const edit = create(AgentSchema, {
      name: "rca-agent",
      kind: AgentKind.AGENT,
      description: "Investigates cluster incidents.",
    });
    await start(edit);
    await waitFor(() =>
      expect(
        (screen.getByLabelText("Instructions") as HTMLTextAreaElement).value,
      ).toMatch(/investigate cluster incidents/),
    );
    expect((screen.getByLabelText(/^Name/) as HTMLInputElement).disabled).toBe(
      true,
    );
    expect(screen.getByRole("button", { name: "Model" }).textContent).toMatch(
      /Sonnet/i,
    );
    expect(
      (screen.getByRole("checkbox", { name: /kubernetes/ }) as HTMLInputElement)
        .checked,
    ).toBe(true);
    expect(screen.getByText("4 of 6 tools")).toBeTruthy();
  });

  it("lets Open through again once the form changed after an ERROR preview", async () => {
    await start();
    await fill("error-agent");
    vi.spyOn(agentsApi, "preview").mockResolvedValue(
      create(PreviewAgentChangeResponseSchema, {
        previewToken: "t",
        messages: [
          create(ValidationMessageSchema, {
            severity: "ERROR",
            file: "x",
            message: "unknown server",
          }),
        ],
      }),
    );
    const button = () =>
      screen.getByRole("button", {
        name: "Open pull request",
      }) as HTMLButtonElement;
    await fireEvent.click(button());
    await screen.findByText("unknown server");
    expect(button().disabled).toBe(true);
    // The findings described the old content: editing it re-enables Open (it
    // previews again and the server decides).
    await fireEvent.input(screen.getByLabelText("Instructions"), {
      target: { value: "A different prompt." },
    });
    expect(button().disabled).toBe(false);
  });

  it("only previews http(s) icons, without a referrer", async () => {
    await start();
    await fill("icon-agent");
    const icon = screen.getByLabelText("Icon URL");
    const chip = () => document.querySelector(".previewchip");
    await fireEvent.input(icon, {
      target: { value: "https://icons.example/a.png" },
    });
    const img = chip()?.querySelector("img");
    expect(img?.getAttribute("src")).toBe("https://icons.example/a.png");
    expect(img?.getAttribute("referrerpolicy")).toBe("no-referrer");
    for (const bad of [
      "javascript:alert(1)",
      "data:image/svg+xml,<svg onload=alert(1)>",
      "ftp://icons.example/a.png",
      "//icons.example/a.png",
    ]) {
      await fireEvent.input(icon, { target: { value: bad } });
      expect(chip()?.querySelector("img"), bad).toBeNull();
    }
    // And submitting such a URL is refused client-side too.
    await fireEvent.input(icon, { target: { value: "javascript:alert(1)" } });
    await fireEvent.click(
      screen.getByRole("button", { name: "Open pull request" }),
    );
    expect(await screen.findByText(/absolute http\(s\) URL/)).toBeTruthy();
  });

  it("preselects approval for tools that look like they change things", async () => {
    await start();
    await fireEvent.click(screen.getByRole("checkbox", { name: /truenas/ }));
    const gated = screen
      .getAllByRole("button", { name: /Require approval for/ })
      .filter((b) => b.getAttribute("aria-pressed") === "true")
      .map((b) => b.getAttribute("aria-label"));
    expect(gated).toContain("Require approval for create_snapshot");
    expect(gated).not.toContain("Require approval for list_shares");
  });

  it("renders user-supplied text escaped in the preview", async () => {
    await start();
    await fill("xss-agent");
    await fireEvent.input(screen.getByLabelText("Instructions"), {
      target: { value: "<img src=x onerror=alert(1)>" },
    });
    vi.spyOn(agentsApi, "preview").mockResolvedValue(
      create(PreviewAgentChangeResponseSchema, {
        previewToken: "t",
        files: [
          {
            path: "agents/xss-agent/app/prompt.configmap.yaml",
            yaml: "prompt.md: <img src=x onerror=alert(1)>",
          },
        ],
      }),
    );
    await fireEvent.click(screen.getByRole("button", { name: "Preview YAML" }));
    const dialog = await screen.findByRole("dialog", { name: "Preview YAML" });
    expect(dialog.querySelector("pre")?.textContent).toContain("<img src=x");
    expect(dialog.querySelector("img")).toBeNull();
  });
});
