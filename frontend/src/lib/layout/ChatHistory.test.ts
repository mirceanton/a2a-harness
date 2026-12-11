import { create } from "@bufbuild/protobuf";
import { fireEvent, render, screen, within } from "@testing-library/svelte";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ChatGroup, ChatSchema } from "../gen/harness/v1/chat_pb";
import { history } from "../chat/history.svelte";
import ChatHistory from "./ChatHistory.svelte";

vi.mock("$app/state", () => ({
  page: { url: new URL("http://localhost/chat/c2") },
}));
vi.mock("$app/navigation", () => ({ afterNavigate: () => {} }));

const chat = (id: string, title: string, agent = "", waiting = false) =>
  create(ChatSchema, {
    id,
    title,
    waitingForApproval: waiting,
    target: agent
      ? { target: { case: "agent", value: { name: agent } } }
      : { target: { case: "model", value: { modelId: "m" } } },
  });

beforeEach(() => {
  history.loaded = true;
  history.filter = { kind: "all" };
  history.agents = ["gitops-fixer", "homelab-team"];
  history.hasMore = false;
  history.groups = [
    {
      group: ChatGroup.TODAY,
      chats: [
        chat("c1", "Pods restarting the most"),
        chat("c2", "NFS mounts failing", "homelab-team", true),
      ],
    },
    {
      group: ChatGroup.YESTERDAY,
      chats: [chat("c3", "Explain this Flux error")],
    },
    { group: ChatGroup.EARLIER, chats: [chat("c4", "ZFS recordsize")] },
  ];
});

describe("ChatHistory", () => {
  it("lists chats under their date groups, linking to each chat", () => {
    render(ChatHistory);
    const labels = ["Today", "Yesterday", "Earlier"].map((l) =>
      screen.getByText(l),
    );
    expect(labels).toHaveLength(3);
    expect(screen.queryByText("This week")).toBeNull();
    expect(
      screen
        .getByRole("link", { name: /Pods restarting/ })
        .getAttribute("href"),
    ).toBe("/chat/c1");
  });

  it("highlights the open chat and marks chats waiting for approval", () => {
    render(ChatHistory);
    const open = screen.getByRole("link", { name: /NFS mounts failing/ });
    expect(open.getAttribute("aria-current")).toBe("page");
    expect(
      within(open).getByRole("img", { name: "Needs approval" }),
    ).toBeTruthy();
    const other = screen.getByRole("link", { name: /Pods restarting/ });
    expect(other.getAttribute("aria-current")).toBeNull();
    expect(
      within(other).queryByRole("img", { name: "Needs approval" }),
    ).toBeNull();
  });

  it("offers All, Model chats and every agent in the filter, wide enough to read", async () => {
    const setFilter = vi.spyOn(history, "setFilter").mockResolvedValue();
    render(ChatHistory);
    const select = screen.getByLabelText("Filter chats") as HTMLSelectElement;
    expect([...select.options].map((o) => o.textContent)).toEqual([
      "All",
      "Model chats",
      "gitops-fixer",
      "homelab-team",
    ]);
    await fireEvent.change(select, { target: { value: "agent:gitops-fixer" } });
    expect(setFilter).toHaveBeenCalledWith({
      kind: "agent",
      name: "gitops-fixer",
    });
    await fireEvent.change(select, { target: { value: "models" } });
    expect(setFilter).toHaveBeenLastCalledWith({ kind: "models" });
  });

  it("shows an empty state and a load-more button when there is more", async () => {
    history.groups = [];
    const { unmount } = render(ChatHistory);
    expect(screen.getByText("Your chats will appear here.")).toBeTruthy();
    unmount();
    history.groups = [{ group: ChatGroup.TODAY, chats: [chat("c1", "One")] }];
    history.hasMore = true;
    const loadMore = vi.spyOn(history, "loadMore").mockResolvedValue();
    render(ChatHistory);
    await fireEvent.click(screen.getByRole("button", { name: "Load more" }));
    expect(loadMore).toHaveBeenCalled();
  });
});
