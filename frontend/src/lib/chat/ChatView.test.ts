import { Code, ConnectError } from "@connectrpc/connect";
import { create } from "@bufbuild/protobuf";
import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/svelte";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { clients } from "../api/clients";
import { connectedApps } from "../connected-apps/client";
import { createClient } from "@connectrpc/connect";
import { AgentService } from "../gen/harness/v1/agent_pb";
import {
  ConnectedAppSchema,
  ConnectedAppStatus,
  CredentialType,
} from "../gen/harness/v1/connected_app_pb";
import { createMockTransport } from "../mock/handlers";
import * as guard from "../auth/guard";
import { ChatErrorCode } from "../gen/harness/v1/chat_pb";
import {
  ApprovalState,
  MessageAuthor,
  MessageSchema,
  ModelTargetSchema,
  TaskState,
  TargetSchema,
} from "../gen/harness/v1/common_pb";
import ChatView from "./ChatView.svelte";
import { Feed, event, snapshot } from "./testing";
import { setDraft } from "./draft.svelte";

const text = (t: string) => [{ content: { case: "text" as const, value: t } }];

/** A ChatService whose streams the test controls; records every request. */
function fakeClient(snap = snapshot(), feeds: Feed[] = [new Feed()]) {
  const calls: { afterEventId: string }[] = [];
  const sends: Record<string, unknown>[] = [];
  let n = 0;
  const client = {
    getChat: vi.fn(async () => snap),
    streamChat: vi.fn((req: { afterEventId: string }) => {
      calls.push({ afterEventId: req.afterEventId });
      return feeds[Math.min(n++, feeds.length - 1)];
    }),
    sendMessage: vi.fn(async (req: { requestId: string; parts: unknown }) => {
      sends.push(req);
      return {
        message: create(MessageSchema, {
          id: "server-1",
          author: MessageAuthor.USER,
          parts: text("hi"),
        }),
      };
    }),
    cancelTurn: vi.fn(async () => ({})),
  };
  return { client, calls, sends };
}
const agents = { listAgents: vi.fn(async () => ({ agents: [] })) };

function view(client: ReturnType<typeof fakeClient>["client"], extra = {}) {
  return render(ChatView, {
    chatId: "c1",
    chatClient: client as never,
    agentClient: agents as never,
    backoff: () => 1,
    ...extra,
  });
}

beforeEach(() => vi.restoreAllMocks());

describe("ChatView", () => {
  beforeEach(() => {
    // jsdom does not implement native dialogs; Playwright covers modal behavior.
    HTMLDialogElement.prototype.show = function () {
      this.open = true;
    };
    HTMLDialogElement.prototype.showModal = HTMLDialogElement.prototype.show;
    HTMLDialogElement.prototype.close = function () {
      this.open = false;
    };
  });

  it("refreshes history and the heading for a streamed title without reloading messages", async () => {
    const feed = new Feed();
    const { client } = fakeClient(snapshot(), [feed]);
    const onactivity = vi.fn();
    view(client, { onactivity });
    feed.title("Test chat");
    feed.keepalive();
    feed.title("Node Health");
    await screen.findByRole("heading", { name: "Node Health" });
    expect(onactivity).toHaveBeenCalledOnce();
    expect(client.getChat).toHaveBeenCalledOnce();
  });

  it("previews uploads as inert text, restores focus and disables expired files", async () => {
    const unsafe = '<img src=x onerror="alert(1)">';
    vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(unsafe));
    const { client } = fakeClient(
      snapshot({
        messages: [
          {
            id: "attachments",
            author: MessageAuthor.USER,
            parts: [
              {
                content: {
                  case: "file",
                  value: {
                    id: "fresh",
                    name: "new.csv",
                    sizeBytes: 42n,
                    downloadUrl: "/api/attachments/fresh",
                  },
                },
              },
              {
                content: {
                  case: "file",
                  value: {
                    id: "gone",
                    name: "old.csv",
                    expired: true,
                    downloadUrl: "/api/attachments/gone",
                  },
                },
              },
            ],
          },
        ],
      }),
    );
    view(client);
    const chip = await screen.findByRole("button", { name: /new.csv/ });
    await fireEvent.click(chip);
    const panel = await screen.findByRole("dialog");
    expect(await within(panel).findByText(unsafe)).toBeTruthy();
    expect(panel.querySelector("img")).toBeNull();
    const link = within(panel).getByRole("link", { name: "Download" });
    expect(link.getAttribute("href")).toBe("/api/attachments/fresh");
    expect(link.getAttribute("download")).toBe("new.csv");
    expect(screen.getByText("old.csv")).toBeTruthy();
    expect(screen.getByText("Expired")).toBeTruthy();
    expect(
      screen.getByRole<HTMLButtonElement>("button", { name: /old.csv/ })
        .disabled,
    ).toBe(true);
    await fireEvent.keyDown(window, { key: "Escape" });
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(document.activeElement).toBe(chip);
  });

  it("shows streamed agent files and keeps the download when access fails", async () => {
    const feed = new Feed();
    const { client } = fakeClient(snapshot(), [feed]);
    const fetch = vi
      .spyOn(globalThis, "fetch")
      .mockResolvedValue(new Response("private", { status: 403 }));
    view(client);
    feed.push(
      event(1, {
        case: "messageCompleted",
        value: {
          message: {
            id: "output",
            author: MessageAuthor.AGENT,
            parts: [
              {
                content: {
                  case: "file",
                  value: {
                    id: "report",
                    name: "result.txt",
                    contentType: "text/plain",
                    downloadUrl: "/api/attachments/report",
                  },
                },
              },
            ],
          },
        },
      }),
    );
    await fireEvent.click(
      await screen.findByRole("button", { name: /result.txt/ }),
    );
    expect(await screen.findByText(/Couldn’t load the preview/)).toBeTruthy();
    expect(fetch).toHaveBeenCalledWith(
      "/api/attachments/report",
      expect.objectContaining({ redirect: "error", mode: "same-origin" }),
    );
    expect(
      screen.getByRole("link", { name: "Download" }).getAttribute("href"),
    ).toBe("/api/attachments/report");
    expect(screen.queryByText("private")).toBeNull();
    await fireEvent.click(
      screen.getByRole("button", { name: "Close preview" }),
    );
    fetch.mockResolvedValueOnce(new Response("Generated report"));
    await fireEvent.click(screen.getByRole("button", { name: /result.txt/ }));
    expect(await screen.findByText("Generated report")).toBeTruthy();
    feed.title("Report analysis");
    await screen.findByRole("heading", { name: "Report analysis" });
    expect(
      within(screen.getByRole("dialog")).getByText("Generated report"),
    ).toBeTruthy();
  });

  it("does not fetch active, oversized or untrusted files on replay", async () => {
    const fetch = vi.spyOn(globalThis, "fetch");
    const { client } = fakeClient(
      snapshot({
        messages: [
          {
            id: "saved",
            author: MessageAuthor.AGENT,
            parts: [
              {
                content: {
                  case: "file",
                  value: {
                    id: "svg",
                    name: "icon.svg",
                    contentType: "image/svg+xml",
                    downloadUrl: "/api/attachments/svg",
                  },
                },
              },
              {
                content: {
                  case: "file",
                  value: {
                    id: "huge",
                    name: "huge.txt",
                    sizeBytes: 9999999n,
                    downloadUrl: "/api/attachments/huge",
                  },
                },
              },
              {
                content: {
                  case: "file",
                  value: {
                    id: "remote",
                    name: "remote.txt",
                    downloadUrl: "https://example.org/file",
                  },
                },
              },
            ],
          },
        ],
      }),
    );
    view(client);
    await fireEvent.click(
      await screen.findByRole("button", { name: /icon.svg/ }),
    );
    expect(await screen.findByText(/isn’t supported/)).toBeTruthy();
    expect(
      screen.getByRole("link", { name: "Download" }).getAttribute("download"),
    ).toBe("icon.svg");
    await fireEvent.click(screen.getByRole("button", { name: /huge.txt/ }));
    expect(await screen.findByText(/too large/)).toBeTruthy();
    expect(
      screen.getByRole<HTMLButtonElement>("button", { name: /remote.txt/ })
        .disabled,
    ).toBe(true);
    expect(
      fetch.mock.calls.filter(
        ([url]) => !String(url).startsWith("/api/harness."),
      ),
    ).toEqual([]);
  });

  it("keeps a failed file-only draft and links its upload after retry", async () => {
    const { client } = fakeClient();
    const attachment = {
      id: "uploaded",
      name: "report.csv",
      downloadUrl: "/api/attachments/uploaded",
      sizeBytes: 3n,
    };
    client.sendMessage.mockResolvedValueOnce({
      message: create(MessageSchema, {
        id: "with-file",
        author: MessageAuthor.USER,
        parts: [{ content: { case: "file", value: attachment } }],
      }),
    });
    const file = new File(["a,b"], attachment.name, { type: "text/csv" });
    vi.spyOn(HTMLInputElement.prototype, "click").mockImplementation(function (
      this: HTMLInputElement,
    ) {
      Object.defineProperty(this, "files", { value: [file] });
      this.dispatchEvent(new Event("change"));
    });
    const realFetch = globalThis.fetch;
    let attempts = 0;
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
      if (input !== "/api/attachments") return realFetch(input, init);
      const form = init?.body as FormData;
      expect(form.get("thread_id")).toBe("c1");
      expect((form.get("file") as File).name).toBe(attachment.name);
      return ++attempts === 1
        ? new Response("storage unavailable", { status: 503 })
        : Response.json({ id: attachment.id }, { status: 201 });
    });

    view(client, { attachmentsAvailable: true });
    await fireEvent.click(
      await screen.findByRole("button", { name: "Attach files" }),
    );
    const send = screen.getByRole<HTMLButtonElement>("button", {
      name: "Send",
    });
    await fireEvent.click(send);
    expect((await screen.findByRole("alert")).textContent).toContain(
      "storage unavailable",
    );
    expect(client.sendMessage).not.toHaveBeenCalled();
    await waitFor(() => expect(send.disabled).toBe(false));
    await fireEvent.click(send);
    vi.mocked(globalThis.fetch).mockResolvedValueOnce(new Response("a,b"));
    await fireEvent.click(
      await within(screen.getByRole("log")).findByRole("button", {
        name: /report.csv/,
      }),
    );
    expect(await screen.findByText("a,b")).toBeTruthy();
    const link = screen.getByRole("link", { name: "Download" });
    expect(link.getAttribute("href")).toBe(attachment.downloadUrl);
    expect(client.sendMessage).toHaveBeenCalledTimes(1);
    expect(client.sendMessage.mock.calls[0][0].parts).toEqual([
      { content: { case: "file", value: { id: attachment.id } } },
    ]);
  });

  it("renders the snapshot, then streams deltas: append, replace and completion", async () => {
    const feed = new Feed();
    const { client } = fakeClient(
      snapshot({
        messages: [
          {
            id: "u1",
            author: MessageAuthor.USER,
            parts: text("Which pods restarted?"),
          },
        ],
      }),
      [feed],
    );
    view(client);
    expect(await screen.findByText("Which pods restarted?")).toBeTruthy();

    feed.keepalive();
    feed.push(
      event(1, {
        case: "taskStateChange",
        value: { taskId: "t", state: TaskState.WORKING },
      }),
      event(2, {
        case: "messageStarted",
        value: { message: { id: "a", agentName: "" } },
      }),
      event(3, {
        case: "messageDelta",
        value: { messageId: "a", text: "Hello ", append: true },
      }),
    );
    expect(await screen.findByText("Hello")).toBeTruthy();
    expect(screen.getByRole("status").textContent).toContain("Working");

    feed.push(
      event(4, {
        case: "messageDelta",
        value: { messageId: "a", text: "world", append: true },
      }),
    );
    await waitFor(() => expect(screen.getByText("Hello world")).toBeTruthy());

    // A non-append delta replaces the text so far.
    feed.push(
      event(5, {
        case: "messageDelta",
        value: {
          messageId: "a",
          text: "Hello, world!",
          append: false,
          lastChunk: true,
        },
      }),
    );
    await waitFor(() => expect(screen.getByText("Hello, world!")).toBeTruthy());
    expect(screen.queryByText("Hello world")).toBeNull();

    feed.push(
      event(6, {
        case: "messageCompleted",
        value: {
          message: {
            id: "a",
            author: MessageAuthor.AGENT,
            parts: text("Hello, world!"),
          },
        },
      }),
      event(7, {
        case: "taskStateChange",
        value: { taskId: "t", state: TaskState.COMPLETED },
      }),
    );
    await waitFor(() => expect(screen.queryByRole("status")).toBeNull());
    expect(screen.getAllByText("Hello, world!")).toHaveLength(1);
  });

  it("shows tool calls as expandable rows with arguments, result and duration", async () => {
    const feed = new Feed();
    const { client } = fakeClient(snapshot(), [feed]);
    view(client);
    await screen.findByLabelText("Conversation");
    feed.push(
      event(1, {
        case: "toolCallStarted",
        value: {
          id: "k",
          serverId: "kubernetes",
          toolName: "list_pods",
          arguments: { sort: "restarts" },
        },
      }),
    );
    const row = (await screen.findByText("list_pods")).closest("details")!;
    expect(row.open).toBe(false);
    expect(within(row).getByText("kubernetes")).toBeTruthy();
    expect(within(row).getByText("sort=restarts")).toBeTruthy();
    expect(within(row).getByText("running…")).toBeTruthy();

    feed.push(
      event(2, {
        case: "toolCallFinished",
        value: {
          id: "k",
          serverId: "kubernetes",
          toolName: "list_pods",
          arguments: { sort: "restarts" },
          result: { count: 42 },
          summary: "42 pods returned",
          durationMs: 180n,
        },
      }),
    );
    await waitFor(() => expect(within(row).queryByText("running…")).toBeNull());
    await fireEvent.click(row.querySelector("summary")!);
    expect(row.open).toBe(true);
    expect(within(row).getByText("42 pods returned · 180 ms")).toBeTruthy();
    expect(row.textContent).toContain('"count": 42');
    expect(row.textContent).toContain('"sort": "restarts"');
  });

  it("groups sub-agent findings and drops the member's duplicate message", async () => {
    const feed = new Feed();
    const { client } = fakeClient(snapshot(), [feed]);
    view(client);
    await screen.findByLabelText("Conversation");
    feed.push(
      event(1, {
        case: "messageStarted",
        value: { message: { id: "m", agentName: "rca-agent" } },
      }),
      event(2, {
        case: "messageCompleted",
        value: {
          message: {
            id: "m",
            agentName: "rca-agent",
            parts: text("14 pods stuck"),
          },
        },
      }),
      event(3, {
        case: "subAgentFinding",
        value: { agentName: "rca-agent", parts: text("14 pods stuck") },
      }),
      event(4, {
        case: "subAgentFinding",
        value: { agentName: "truenas-agent", parts: text("NFS healthy") },
      }),
    );
    const list = await screen.findByRole("list", {
      name: "Findings from the team",
    });
    expect(within(list).getAllByRole("listitem")).toHaveLength(2);
    expect(screen.getAllByText("14 pods stuck")).toHaveLength(1);
  });

  it("renders an unresolved approval and blocks the composer", async () => {
    const feed = new Feed();
    const { client } = fakeClient(snapshot(), [feed]);
    view(client);
    await screen.findByLabelText("Conversation");
    feed.push(
      event(1, {
        case: "approvalRequested",
        value: {
          taskId: "t",
          agentName: "gitops-fixer",
          state: ApprovalState.PENDING,
          description: "Open a PR restoring the srcnat exclusion",
        },
      }),
      event(2, {
        case: "taskStateChange",
        value: { taskId: "t", state: TaskState.INPUT_REQUIRED },
      }),
    );
    const card = await screen.findByRole("region", {
      name: "Approval request",
    });
    expect(card.textContent).toContain("Approval needed · gitops-fixer");
    expect(card.textContent).toContain("Needs approval");
    expect(card.textContent).toContain(
      "Open a PR restoring the srcnat exclusion",
    );
    for (const name of ["Approve", "Reject"]) {
      expect(
        (within(card).getByRole("button", { name }) as HTMLButtonElement)
          .disabled,
      ).toBe(true);
    }
    expect(
      (screen.getByLabelText("Message") as HTMLTextAreaElement).disabled,
    ).toBe(true);
    expect(screen.getByText(/Waiting for your approval/)).toBeTruthy();
  });

  it("resumes from the last applied event after a dropped stream, without duplicates", async () => {
    const first = new Feed();
    const second = new Feed();
    const { client, calls } = fakeClient(snapshot(), [first, second]);
    view(client);
    await screen.findByLabelText("Conversation");
    first.push(
      event(1, { case: "messageStarted", value: { message: { id: "a" } } }),
      event(2, {
        case: "messageDelta",
        value: { messageId: "a", text: "one ", append: true },
      }),
      event(3, {
        case: "messageDelta",
        value: { messageId: "a", text: "two ", append: true },
      }),
    );
    await screen.findByText("one two");
    first.fail(new ConnectError("network", Code.Unavailable));

    await waitFor(() => expect(calls).toHaveLength(2));
    expect(calls[0].afterEventId).toBe("");
    expect(calls[1].afterEventId).toBe("3"); // exclusive cursor: resumes after the last applied event
    // The server may repeat what the client already has; it must not show twice.
    second.push(
      event(3, {
        case: "messageDelta",
        value: { messageId: "a", text: "two ", append: true },
      }),
      event(4, {
        case: "messageDelta",
        value: { messageId: "a", text: "three", append: true },
      }),
    );
    await screen.findByText("one two three");
    expect(screen.queryByText(/one two two/)).toBeNull();
  });

  it("starts the stream at the snapshot's cursor and ignores keepalives", async () => {
    const feed = new Feed();
    const snap = snapshot({
      events: [
        event(7, { case: "messageStarted", value: { message: { id: "a" } } }),
        event(8, {
          case: "messageDelta",
          value: { messageId: "a", text: "done already" },
        }),
      ],
      lastEventId: "8",
    });
    const { client, calls } = fakeClient(snap, [feed]);
    view(client);
    await screen.findByText("done already");
    await waitFor(() => expect(calls).toHaveLength(1));
    expect(calls[0].afterEventId).toBe("8");
    feed.keepalive();
    feed.keepalive();
    await new Promise((r) => setTimeout(r, 20));
    expect(screen.getAllByText("done already")).toHaveLength(1);
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("shows budget and not-connected notices", async () => {
    const feed = new Feed();
    const { client } = fakeClient(snapshot(), [feed]);
    view(client);
    await screen.findByLabelText("Conversation");
    feed.push(
      event(1, {
        case: "error",
        value: { code: ChatErrorCode.BUDGET_REACHED, message: "429" },
      }),
      event(2, {
        case: "error",
        value: {
          code: ChatErrorCode.NOT_CONNECTED,
          message: "x",
          appId: "github",
        },
      }),
      event(3, {
        case: "error",
        value: { code: ChatErrorCode.OTHER, message: "Model exploded" },
      }),
    );
    await waitFor(() => expect(screen.getAllByRole("alert")).toHaveLength(3));
    const alerts = screen.getAllByRole("alert");
    expect(alerts[0].textContent).toContain("Budget reached");
    expect(alerts[1].textContent).toContain("Connect github");
    expect(alerts[1].textContent).toContain("as you");
    expect(
      within(alerts[1])
        .getByRole("link", { name: "Connect" })
        .getAttribute("href"),
    ).toBe("/profile/apps?connect=github");
    expect(alerts[2].textContent).toContain("Model exploded");
  });

  it("tells an expired session and a throttled model apart from a spent budget", async () => {
    const feed = new Feed();
    const { client } = fakeClient(snapshot(), [feed]);
    view(client);
    await screen.findByLabelText("Conversation");
    feed.push(
      event(1, {
        case: "error",
        value: { code: ChatErrorCode.SESSION_EXPIRED, message: "" },
      }),
      event(2, {
        case: "error",
        value: { code: ChatErrorCode.RATE_LIMITED, message: "" },
      }),
    );
    await waitFor(() => expect(screen.getAllByRole("alert")).toHaveLength(2));
    const alerts = screen.getAllByRole("alert");
    expect(alerts[0].textContent).toContain("Session expired");
    expect(alerts[0].textContent).toContain("Send the message again");
    expect(alerts[1].textContent).toContain("Model busy");
    expect(alerts[1].textContent).not.toContain("Budget reached");
  });

  it("renders the generic agent's refusals: connect link, reconnect, not allowed", async () => {
    const feed = new Feed();
    const { client } = fakeClient(snapshot(), [feed]);
    view(client);
    await screen.findByLabelText("Conversation");
    feed.push(
      event(1, {
        case: "error",
        value: {
          code: ChatErrorCode.NOT_CONNECTED,
          message: "gh is not connected",
          appId: "gh",
          connectUrl: "/profile/apps?connect=gh",
        },
      }),
      event(2, {
        case: "error",
        value: {
          code: ChatErrorCode.NOT_CONNECTED,
          message: "x",
          appId: "gh",
          connectUrl: "https://evil.example/connect",
        },
      }),
      event(3, {
        case: "error",
        value: {
          code: ChatErrorCode.UPSTREAM_UNAUTHORIZED,
          message: "gh: rejected",
          appId: "gh",
        },
      }),
      event(4, {
        case: "error",
        value: {
          code: ChatErrorCode.NOT_ALLOWED,
          message: 'model "x" is not allowed',
        },
      }),
      event(5, {
        case: "error",
        value: {
          code: ChatErrorCode.NOT_CONNECTED,
          message: "x",
          appId: "gh",
          connectUrl: "/\\evil.example/connect",
        },
      }),
      event(6, {
        case: "error",
        value: {
          code: ChatErrorCode.NOT_CONNECTED,
          message: "x",
          appId: "gh",
          connectUrl: "/\n/evil.example/connect",
        },
      }),
    );
    await waitFor(() => expect(screen.getAllByRole("alert")).toHaveLength(6));
    const alerts = screen.getAllByRole("alert");
    const href = (i: number) =>
      within(alerts[i]).getByRole("link").getAttribute("href");
    expect(href(0)).toBe("/profile/apps?connect=gh"); // same-origin connect_url is followed
    expect(href(1)).toBe("/profile/apps?connect=gh"); // an off-site URL is never followed
    expect(href(4)).toBe("/profile/apps?connect=gh"); // "/\host" parses off-site
    expect(href(5)).toBe("/profile/apps?connect=gh"); // a stripped newline must not turn it off-site
    expect(alerts[2].textContent).toContain("Reconnect gh");
    expect(alerts[3].textContent).toContain('model "x" is not allowed');
  });

  it("connect prompt: Retry resends the last user message once connected", async () => {
    const feed = new Feed();
    const { client, sends } = fakeClient(
      snapshot({
        messages: [
          {
            id: "u1",
            author: MessageAuthor.USER,
            parts: text("Check the cluster"),
          },
        ],
      }),
      [feed],
    );
    vi.spyOn(connectedApps, "list").mockResolvedValue([
      create(ConnectedAppSchema, {
        id: "github",
        name: "GitHub",
        status: ConnectedAppStatus.CONNECTED,
        credentialType: CredentialType.OAUTH,
        mcpServerIds: ["github"],
      }),
    ]);
    view(client);
    await screen.findByLabelText("Conversation");
    feed.push(
      event(1, {
        case: "error",
        value: {
          code: ChatErrorCode.NOT_CONNECTED,
          message: "github is not connected",
          appId: "github",
        },
      }),
    );
    expect(await screen.findByText(/GitHub is connected/)).toBeTruthy();
    expect(screen.getByText(/use github as you/)).toBeTruthy();
    await fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    await waitFor(() => expect(sends).toHaveLength(1));
    expect(sends[0].parts).toEqual([
      { content: { case: "text", value: "Check the cluster" } },
    ]);
  });

  it("sends with a client request id, shows the message at once, and stops a running turn", async () => {
    const feed = new Feed();
    const { client, sends } = fakeClient(snapshot(), [feed]);
    view(client);
    const box = (await screen.findByLabelText(
      "Message",
    )) as HTMLTextAreaElement;
    await fireEvent.input(box, { target: { value: "How is the cluster?" } });
    await fireEvent.click(screen.getByRole("button", { name: "Send" }));

    expect(await screen.findByText("How is the cluster?")).toBeTruthy();
    expect(sends).toHaveLength(1);
    expect(sends[0].requestId).toMatch(/^[0-9a-f-]{36}$/);
    expect(sends[0]).toMatchObject({
      chatId: "c1",
      parts: [{ content: { case: "text", value: "How is the cluster?" } }],
    });
    // After the server accepted it the turn counts as running, so the composer waits and Stop appears.
    await waitFor(() => expect(box.disabled).toBe(true));
    await fireEvent.click(screen.getByRole("button", { name: "Stop" }));
    expect(client.cancelTurn).toHaveBeenCalledWith({ chatId: "c1" });

    feed.push(
      event(1, {
        case: "taskStateChange",
        value: { taskId: "t", state: TaskState.COMPLETED },
      }),
    );
    await waitFor(() => expect(box.disabled).toBe(false));
  });

  it("updates the model header after a successful changed target send", async () => {
    vi.spyOn(clients, "agent", "get").mockReturnValue(
      createClient(AgentService, createMockTransport()),
    );
    const { client } = fakeClient(
      snapshot({
        chat: {
          id: "c1",
          title: "Test chat",
          targetLocked: true,
          target: {
            target: {
              case: "model",
              value: { modelId: "sonnet", mcpServerIds: ["kubernetes"] },
            },
          },
        },
      }),
    );
    view(client);
    await screen.findByText("sonnet · kubernetes");
    await fireEvent.click(
      await screen.findByRole("button", { name: /sonnet 5.5/i }),
    );
    await fireEvent.click(screen.getByRole("menuitemradio", { name: /qwen/i }));
    const box = screen.getByLabelText("Message");
    await fireEvent.input(box, { target: { value: "hello" } });
    await fireEvent.click(screen.getByRole("button", { name: "Send" }));
    await screen.findByText("qwen · kubernetes");
    expect(client.sendMessage).toHaveBeenCalled();
  });

  it("marks a refused send and shows why", async () => {
    const { client } = fakeClient();
    client.sendMessage.mockRejectedValueOnce(
      new ConnectError(
        "a turn is already running in this chat",
        Code.FailedPrecondition,
      ),
    );
    view(client);
    const box = (await screen.findByLabelText(
      "Message",
    )) as HTMLTextAreaElement;
    await fireEvent.input(box, { target: { value: "again" } });
    await fireEvent.click(screen.getByRole("button", { name: "Send" }));
    expect(await screen.findByText("Not sent")).toBeTruthy();
    expect((await screen.findByRole("alert")).textContent).toContain(
      "already running",
    );
  });

  it("sends the browser to login when the stream is unauthenticated, and stops retrying", async () => {
    const redirect = vi
      .spyOn(guard, "redirectIfUnauthenticated")
      .mockImplementation(
        (e) => e instanceof ConnectError && e.code === Code.Unauthenticated,
      );
    const feed = new Feed();
    const { client, calls } = fakeClient(snapshot(), [feed]);
    view(client);
    await screen.findByLabelText("Conversation");
    feed.fail(new ConnectError("expired", Code.Unauthenticated));
    await waitFor(() => expect(redirect).toHaveBeenCalled());
    await new Promise((r) => setTimeout(r, 30));
    expect(calls).toHaveLength(1);
  });

  it("says so when the chat does not exist", async () => {
    const { client } = fakeClient();
    client.getChat.mockRejectedValueOnce(
      new ConnectError("chat not found", Code.NotFound),
    );
    view(client);
    expect((await screen.findByRole("alert")).textContent).toContain(
      "doesn't exist",
    );
  });

  it("renders agent text as sanitised markdown", async () => {
    const feed = new Feed();
    const { client } = fakeClient(snapshot(), [feed]);
    view(client);
    await screen.findByLabelText("Conversation");
    feed.push(
      event(1, { case: "messageStarted", value: { message: { id: "a" } } }),
      event(2, {
        case: "messageDelta",
        value: {
          messageId: "a",
          text: "**bold** `code` <img src=x onerror=alert(1)> [x](javascript:alert(1))",
        },
      }),
    );
    const strong = await screen.findByText("bold");
    expect(strong.tagName).toBe("STRONG");
    const log = screen.getByRole("log");
    expect(log.querySelector("img")).toBeNull();
    expect(log.textContent).toContain("<img src=x onerror=alert(1)>"); // shown as text, not parsed
    expect(log.querySelector("a")?.hasAttribute("href")).toBe(false); // javascript: link stripped
  });

  it("sends a draft handed off from the home page, shows it as pending, then confirms it", async () => {
    const feed = new Feed();
    const { client, sends } = fakeClient(
      snapshot({
        chat: {
          id: "c1",
          title: "",
          targetLocked: false,
          target: {
            target: {
              case: "model",
              value: { modelId: "sonnet", mcpServerIds: [] },
            },
          },
        },
      }),
      [feed],
    );
    // Simulate the home page handing off a pending first message.
    setDraft({
      text: "Hello from home",
      target: create(TargetSchema, {
        target: {
          case: "model",
          value: create(ModelTargetSchema, {
            modelId: "sonnet",
            mcpServerIds: [],
          }),
        },
      }),
      attachments: [],
    });

    view(client);

    // The pending user bubble appears immediately, before the server answers.
    const bubble = await screen.findByText("Hello from home");
    expect(bubble.closest(".user")?.classList.contains("pending")).toBe(true);

    // ChatView called sendMessage exactly once with the draft content.
    await waitFor(() => expect(sends).toHaveLength(1));
    expect(sends[0].parts).toEqual([
      { content: { case: "text", value: "Hello from home" } },
    ]);

    // Once sendMessage resolved, the message is confirmed (no longer pending).
    await waitFor(() => {
      const el = screen.getByText("Hello from home").closest(".user");
      expect(el?.className).not.toContain("pending");
    });
    expect(screen.queryByText("Not sent")).toBeNull();
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("marks a draft as not sent when sendMessage fails, and shows the error", async () => {
    const feed = new Feed();
    const { client } = fakeClient(snapshot(), [feed]);
    client.sendMessage.mockRejectedValueOnce(
      new ConnectError("network error", Code.Unavailable),
    );

    setDraft({
      text: "Doomed message",
      target: create(TargetSchema, {
        target: {
          case: "model",
          value: create(ModelTargetSchema, {
            modelId: "sonnet",
            mcpServerIds: [],
          }),
        },
      }),
      attachments: [],
    });

    view(client);

    // The message appears (as pending at first).
    const bubble = await screen.findByText("Doomed message");
    await waitFor(() => expect(screen.getByText("Not sent")).toBeTruthy());
    expect(bubble.closest(".user")?.classList.contains("pending")).toBe(false);

    // An error notice explains why.
    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toContain("network error");
  });

  it("does not send the draft when the component is already tearing down", async () => {
    const feed = new Feed();
    const { client, sends } = fakeClient(snapshot(), [feed]);

    setDraft({
      text: "Too late",
      target: create(TargetSchema, {
        target: {
          case: "model",
          value: create(ModelTargetSchema, {
            modelId: "sonnet",
            mcpServerIds: [],
          }),
        },
      }),
      attachments: [],
    });

    // cause getChat to reject after a tick so run() has already set up its
    // AbortSignal before it gets to the draft check.
    client.getChat.mockImplementationOnce(
      () =>
        new Promise((_, reject) =>
          setTimeout(() => reject(new ConnectError("gone", Code.Aborted)), 0),
        ),
    );

    const { unmount } = view(client);
    unmount();
    // Let any pending micro-tasks settle.
    await new Promise((r) => setTimeout(r, 10));
    expect(sends).toHaveLength(0);
  });
});
