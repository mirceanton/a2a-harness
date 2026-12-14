import { describe, expect, it, vi } from "vitest";
import { create } from "@bufbuild/protobuf";
import { ChatGroup, ListChatsResponseSchema } from "../gen/harness/v1/chat_pb";
import { ChatHistory } from "./history.svelte";
import { mergeGroups, request } from "./groups";

const chat = (id: string) => ({ id, title: id });
const page = (groups: [ChatGroup, string[]][], next = "") =>
  create(ListChatsResponseSchema, {
    groups: groups.map(([group, ids]) => ({ group, chats: ids.map(chat) })),
    nextPageToken: next,
  });

describe("mergeGroups", () => {
  it("merges a group that continues on the next page and keeps the bucket order", () => {
    const first = page([
      [ChatGroup.TODAY, ["a", "b"]],
      [ChatGroup.YESTERDAY, ["c"]],
    ]).groups;
    const second = page([
      [ChatGroup.YESTERDAY, ["d"]],
      [ChatGroup.EARLIER, ["e"]],
    ]).groups;
    const merged = mergeGroups(first, second);
    expect(merged.map((g) => [g.group, g.chats.map((c) => c.id)])).toEqual([
      [ChatGroup.TODAY, ["a", "b"]],
      [ChatGroup.YESTERDAY, ["c", "d"]],
      [ChatGroup.EARLIER, ["e"]],
    ]);
  });

  it("does not repeat a chat that moved between pages, and drops empty groups", () => {
    const merged = mergeGroups(
      page([[ChatGroup.TODAY, ["a"]]]).groups,
      page([
        [ChatGroup.TODAY, ["a", "b"]],
        [ChatGroup.THIS_WEEK, []],
      ]).groups,
    );
    expect(merged).toHaveLength(1);
    expect(merged[0].chats.map((c) => c.id)).toEqual(["a", "b"]);
  });
});

describe("request", () => {
  it("maps the filter and carries the time zone", () => {
    expect(request({ kind: "models" }, "", "Europe/Bucharest")).toMatchObject({
      filter: { case: "modelChats", value: true },
      timeZone: "Europe/Bucharest",
    });
    expect(request({ kind: "agent", name: "x" }, "tok", "UTC")).toMatchObject({
      filter: { case: "agentName", value: "x" },
      pageToken: "tok",
    });
    expect(request({ kind: "all" }, "", "UTC").filter).toBeUndefined();
    expect(request({ kind: "archived" }, "", "UTC")).toMatchObject({
      archived: true,
    });
    expect(request({ kind: "all" }, "", "UTC").archived).toBeUndefined();
  });
});

function fake(pages: ReturnType<typeof page>[]) {
  const listChats = vi.fn(
    async (req: { pageToken: string }) =>
      pages[req.pageToken ? Number(req.pageToken) : 0],
  );
  const listAgents = vi.fn(async () => ({
    agents: [{ name: "gitops-fixer" }, { name: "homelab-team" }],
  }));
  return {
    listChats,
    listAgents,
    history: new ChatHistory(
      { listChats } as never,
      { listAgents } as never,
      () => "Europe/Bucharest",
    ),
  };
}

describe("ChatHistory", () => {
  it("loads, pages with the browser time zone, and merges continuing groups", async () => {
    const { history, listChats } = fake([
      page(
        [
          [ChatGroup.TODAY, ["a"]],
          [ChatGroup.YESTERDAY, ["b"]],
        ],
        "1",
      ),
      page([[ChatGroup.YESTERDAY, ["c"]]]),
    ]);
    await history.init();
    expect(listChats).toHaveBeenCalledWith(
      expect.objectContaining({ timeZone: "Europe/Bucharest" }),
    );
    // The first page was shorter than a screenful, so the next one is fetched right away.
    expect(history.groups.map((g) => g.chats.map((c) => c.id))).toEqual([
      ["a"],
      ["b", "c"],
    ]);
    expect(history.hasMore).toBe(false);
    expect(history.agents).toEqual(["gitops-fixer", "homelab-team"]);
  });

  it("loads more on demand", async () => {
    const big = Array.from({ length: 30 }, (_, i) => `t${i}`);
    const { history } = fake([
      page([[ChatGroup.TODAY, big]], "1"),
      page([[ChatGroup.EARLIER, ["old"]]]),
    ]);
    await history.init();
    expect(history.hasMore).toBe(true);
    await history.loadMore();
    expect(history.groups.map((g) => g.group)).toEqual([
      ChatGroup.TODAY,
      ChatGroup.EARLIER,
    ]);
    expect(history.hasMore).toBe(false);
  });

  it("restarts from the first page when the filter changes, and refresh keeps the loaded depth", async () => {
    const { history, listChats } = fake([page([[ChatGroup.TODAY, ["a"]]])]);
    await history.init();
    await history.setFilter({ kind: "agent", name: "gitops-fixer" });
    expect(listChats).toHaveBeenLastCalledWith(
      expect.objectContaining({
        filter: { case: "agentName", value: "gitops-fixer" },
        pageToken: "",
      }),
    );
    await history.refresh();
    expect(history.groups).toHaveLength(1);
  });

  it("ignores a response that a newer refresh superseded", async () => {
    let release!: () => void;
    const slow = new Promise<void>((r) => (release = r));
    const calls: number[] = [];
    const listChats = vi.fn(async () => {
      const n = calls.push(calls.length);
      if (n === 1) await slow;
      return n === 1
        ? page([[ChatGroup.TODAY, ["stale"]]])
        : page([[ChatGroup.TODAY, ["fresh"]]]);
    });
    const history = new ChatHistory(
      { listChats } as never,
      { listAgents: async () => ({ agents: [] }) } as never,
      () => "UTC",
    );
    const first = history.refresh();
    await history.refresh();
    release();
    await first;
    expect(history.groups[0].chats[0].id).toBe("fresh");
  });
});
