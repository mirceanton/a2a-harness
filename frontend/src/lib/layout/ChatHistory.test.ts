import { create } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { fireEvent, render, screen, within } from "@testing-library/svelte";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { clients } from "../api/clients";
import {
  ArchiveChatResponseSchema,
  ChatGroup,
  ChatSchema,
  DeleteChatResponseSchema,
  RegenerateChatTitleResponseSchema,
  RenameChatResponseSchema,
  UnarchiveChatResponseSchema,
} from "../gen/harness/v1/chat_pb";
import { history } from "../chat/history.svelte";
import ChatHistory from "./ChatHistory.svelte";

const goto = vi.fn();
vi.mock("$app/state", () => ({
  page: { url: new URL("http://localhost/chat/c2") },
}));
vi.mock("$app/navigation", () => ({
  afterNavigate: () => {},
  goto: (...args: unknown[]) => goto(...args),
}));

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

afterEach(() => {
  vi.restoreAllMocks();
  goto.mockClear();
});

/** Opens the row's actions menu through its kebab button. */
async function openMenu(title: string) {
  await fireEvent.click(
    screen.getByRole("button", { name: `Actions for ${title}` }),
  );
  return screen.getByRole("menu", { name: "Chat actions" });
}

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

  it("offers All, Model chats, Archived and every agent in the filter", async () => {
    const setFilter = vi.spyOn(history, "setFilter").mockResolvedValue();
    render(ChatHistory);
    const open = async () => {
      await fireEvent.click(
        screen.getByRole("button", { name: "Filter chats" }),
      );
      return screen.getAllByRole("option");
    };
    const options = await open();
    expect(options.map((o) => o.textContent?.trim())).toEqual([
      "All",
      "Model chats",
      "Archived",
      "gitops-fixer",
      "homelab-team",
    ]);
    await fireEvent.click(options[3]);
    expect(setFilter).toHaveBeenCalledWith({
      kind: "agent",
      name: "gitops-fixer",
    });
    await fireEvent.click((await open())[1]);
    expect(setFilter).toHaveBeenLastCalledWith({ kind: "models" });
    await fireEvent.click((await open())[2]);
    expect(setFilter).toHaveBeenLastCalledWith({ kind: "archived" });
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

  it("shows an archived-specific empty state", () => {
    history.filter = { kind: "archived" };
    history.groups = [];
    render(ChatHistory);
    expect(screen.getByText("No archived chats.")).toBeTruthy();
  });
});

describe("ChatHistory row actions", () => {
  it("opens an accessible menu from the row's actions button", async () => {
    render(ChatHistory);
    const kebab = screen.getByRole("button", {
      name: "Actions for Pods restarting the most",
    });
    expect(kebab.getAttribute("aria-haspopup")).toBe("menu");
    expect(kebab.getAttribute("aria-expanded")).toBe("false");
    const menu = await openMenu("Pods restarting the most");
    expect(kebab.getAttribute("aria-expanded")).toBe("true");
    expect(
      within(menu)
        .getAllByRole("menuitem")
        .map((i) => i.textContent),
    ).toEqual(["Rename…", "Regenerate title", "Archive", "Delete…"]);
    // Focus lands on the first item for keyboard users.
    expect(document.activeElement).toBe(
      within(menu).getByRole("menuitem", { name: "Rename…" }),
    );
  });

  it("opens the menu on right-click and closes it with Escape, returning focus", async () => {
    render(ChatHistory);
    const link = screen.getByRole("link", { name: /Pods restarting/ });
    await fireEvent.contextMenu(link);
    const menu = screen.getByRole("menu", { name: "Chat actions" });
    await fireEvent.keyDown(menu, { key: "Escape" });
    expect(screen.queryByRole("menu")).toBeNull();
    expect(document.activeElement).toBe(link);
  });

  it("opens the menu with Shift+F10 on the row link", async () => {
    render(ChatHistory);
    const link = screen.getByRole("link", { name: /ZFS recordsize/ });
    await fireEvent.keyDown(link, { key: "F10", shiftKey: true });
    expect(screen.getByRole("menu", { name: "Chat actions" })).toBeTruthy();
  });

  it("cycles menu items with the arrow, Home and End keys", async () => {
    render(ChatHistory);
    const menu = await openMenu("Pods restarting the most");
    const items = within(menu).getAllByRole("menuitem");
    await fireEvent.keyDown(menu, { key: "ArrowDown" });
    expect(document.activeElement).toBe(items[1]);
    await fireEvent.keyDown(menu, { key: "End" });
    expect(document.activeElement).toBe(items[3]);
    await fireEvent.keyDown(menu, { key: "Home" });
    expect(document.activeElement).toBe(items[0]);
    await fireEvent.keyDown(menu, { key: "ArrowUp" });
    expect(document.activeElement).toBe(items[3]);
  });

  it("closes the menu when clicking outside", async () => {
    render(ChatHistory);
    await openMenu("Pods restarting the most");
    await fireEvent.mouseDown(document.body);
    expect(screen.queryByRole("menu")).toBeNull();
  });

  it("renames a chat through the dialog and refreshes the history", async () => {
    const renameChat = vi
      .spyOn(clients.chat, "renameChat")
      .mockResolvedValue(
        create(RenameChatResponseSchema, { chat: chat("c1", "New name") }),
      );
    const refresh = vi.spyOn(history, "refresh").mockResolvedValue();
    render(ChatHistory);
    const menu = await openMenu("Pods restarting the most");
    await fireEvent.click(
      within(menu).getByRole("menuitem", { name: "Rename…" }),
    );
    const dialog = screen.getByRole("dialog", { name: "Rename chat" });
    const input = within(dialog).getByLabelText("Title") as HTMLInputElement;
    expect(input.value).toBe("Pods restarting the most");
    await fireEvent.input(input, { target: { value: "  New name  " } });
    await fireEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    expect(renameChat).toHaveBeenCalledWith({
      chatId: "c1",
      title: "New name",
    });
    expect(refresh).toHaveBeenCalled();
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(screen.getByRole("status").textContent).toContain("Chat renamed.");
  });

  it("rejects an empty title without calling the backend", async () => {
    const renameChat = vi.spyOn(clients.chat, "renameChat");
    render(ChatHistory);
    const menu = await openMenu("Pods restarting the most");
    await fireEvent.click(
      within(menu).getByRole("menuitem", { name: "Rename…" }),
    );
    const dialog = screen.getByRole("dialog", { name: "Rename chat" });
    const input = within(dialog).getByLabelText("Title");
    await fireEvent.input(input, { target: { value: "   " } });
    await fireEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    expect(renameChat).not.toHaveBeenCalled();
    expect(within(dialog).getByRole("alert").textContent).toContain(
      "can’t be empty",
    );
  });

  it("archives a chat, refreshes, and offers Undo", async () => {
    const archiveChat = vi.spyOn(clients.chat, "archiveChat").mockResolvedValue(
      create(ArchiveChatResponseSchema, {
        chat: chat("c1", "Pods restarting the most"),
      }),
    );
    const unarchiveChat = vi
      .spyOn(clients.chat, "unarchiveChat")
      .mockResolvedValue(
        create(UnarchiveChatResponseSchema, {
          chat: chat("c1", "Pods restarting the most"),
        }),
      );
    const refresh = vi.spyOn(history, "refresh").mockResolvedValue();
    render(ChatHistory);
    const menu = await openMenu("Pods restarting the most");
    await fireEvent.click(
      within(menu).getByRole("menuitem", { name: "Archive" }),
    );
    expect(archiveChat).toHaveBeenCalledWith({ chatId: "c1" });
    expect(refresh).toHaveBeenCalled();
    const status = screen.getByRole("status");
    expect(status.textContent).toContain("Chat archived.");
    await fireEvent.click(within(status).getByRole("button", { name: "Undo" }));
    expect(unarchiveChat).toHaveBeenCalledWith({ chatId: "c1" });
  });

  it("confirms before deleting, then navigates away when the open chat is deleted", async () => {
    const deleteChat = vi
      .spyOn(clients.chat, "deleteChat")
      .mockResolvedValue(create(DeleteChatResponseSchema, {}));
    const refresh = vi.spyOn(history, "refresh").mockResolvedValue();
    render(ChatHistory);
    const menu = await openMenu("NFS mounts failing");
    await fireEvent.click(
      within(menu).getByRole("menuitem", { name: "Delete…" }),
    );
    const dialog = screen.getByRole("dialog", { name: "Delete this chat?" });
    expect(dialog.textContent).toContain("permanently deleted");
    expect(dialog.textContent).toContain("can’t be undone");
    expect(deleteChat).not.toHaveBeenCalled();
    // Cancel keeps the chat.
    await fireEvent.click(
      within(dialog).getByRole("button", { name: "Cancel" }),
    );
    expect(deleteChat).not.toHaveBeenCalled();
    expect(screen.queryByRole("dialog")).toBeNull();
    // Confirm deletes it; c2 is the open chat, so the app leaves the chat page.
    const again = await openMenu("NFS mounts failing");
    await fireEvent.click(
      within(again).getByRole("menuitem", { name: "Delete…" }),
    );
    const confirm = screen.getByRole("dialog", { name: "Delete this chat?" });
    await fireEvent.click(
      within(confirm).getByRole("button", { name: "Delete chat" }),
    );
    expect(deleteChat).toHaveBeenCalledWith({ chatId: "c2" });
    expect(goto).toHaveBeenCalledWith("/");
    expect(refresh).toHaveBeenCalled();
  });

  it("regenerates the title and schedules a history refresh", async () => {
    const regenerateChatTitle = vi
      .spyOn(clients.chat, "regenerateChatTitle")
      .mockResolvedValue(create(RegenerateChatTitleResponseSchema, {}));
    const refreshSoon = vi
      .spyOn(history, "refreshSoon")
      .mockImplementation(() => {});
    render(ChatHistory);
    const menu = await openMenu("Pods restarting the most");
    await fireEvent.click(
      within(menu).getByRole("menuitem", { name: "Regenerate title" }),
    );
    expect(regenerateChatTitle).toHaveBeenCalledWith({ chatId: "c1" });
    expect(refreshSoon).toHaveBeenCalled();
    expect(screen.getByRole("status").textContent).toContain(
      "A new title is being generated.",
    );
  });

  it("explains when automatic titles are not configured", async () => {
    vi.spyOn(clients.chat, "regenerateChatTitle").mockRejectedValue(
      new ConnectError(
        "automatic titles are not available yet",
        Code.Unimplemented,
      ),
    );
    render(ChatHistory);
    const menu = await openMenu("Pods restarting the most");
    await fireEvent.click(
      within(menu).getByRole("menuitem", { name: "Regenerate title" }),
    );
    expect(screen.getByRole("alert").textContent).toContain(
      "Automatic titles aren’t available on this deployment yet.",
    );
  });

  it("surfaces action failures without touching the list", async () => {
    vi.spyOn(clients.chat, "archiveChat").mockRejectedValue(
      new ConnectError("boom", Code.Internal),
    );
    const refresh = vi.spyOn(history, "refresh").mockResolvedValue();
    render(ChatHistory);
    const menu = await openMenu("Pods restarting the most");
    await fireEvent.click(
      within(menu).getByRole("menuitem", { name: "Archive" }),
    );
    expect(screen.getByRole("alert").textContent).toContain(
      "Couldn’t archive the chat.",
    );
    expect(refresh).not.toHaveBeenCalled();
  });

  it("offers Unarchive instead of Archive on archived chats", async () => {
    history.filter = { kind: "archived" };
    history.groups = [
      {
        group: ChatGroup.EARLIER,
        chats: [
          create(ChatSchema, {
            id: "c9",
            title: "Old archived chat",
            archived: true,
            target: { target: { case: "model", value: { modelId: "m" } } },
          }),
        ],
      },
    ];
    const unarchiveChat = vi
      .spyOn(clients.chat, "unarchiveChat")
      .mockResolvedValue(
        create(UnarchiveChatResponseSchema, {
          chat: chat("c9", "Old archived chat"),
        }),
      );
    vi.spyOn(history, "refresh").mockResolvedValue();
    render(ChatHistory);
    const menu = await openMenu("Old archived chat");
    expect(
      within(menu).queryByRole("menuitem", { name: "Archive" }),
    ).toBeNull();
    await fireEvent.click(
      within(menu).getByRole("menuitem", { name: "Unarchive" }),
    );
    expect(unarchiveChat).toHaveBeenCalledWith({ chatId: "c9" });
  });
});
