import { clients } from "../api/clients";
import { redirectIfUnauthenticated } from "../auth/guard";
import type { Chat } from "../gen/harness/v1/chat_pb";
import { mergeGroups, request, type Filter, type Group } from "./groups";
import type { ChatClient } from "./stream";

export { GROUP_LABELS, mergeGroups, type Filter, type Group } from "./groups";

export function browserTimeZone(): string {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
  } catch {
    return "UTC";
  }
}

/**
 * Paginates ListChats to the end and returns a flat newest-first list.
 * ListChats filters one archive state at a time, so an undefined `archived`
 * makes two passes (active, then archived) and merges them.
 */
export async function listAllChats(
  opts: { archived?: boolean; agentName?: string } = {},
): Promise<Chat[]> {
  const states = opts.archived === undefined ? [false, true] : [opts.archived];
  const out: Chat[] = [];
  for (const archived of states) {
    let pageToken = "";
    do {
      const page = await clients.chat.listChats({
        pageSize: 100,
        pageToken,
        timeZone: browserTimeZone(),
        archived,
        ...(opts.agentName
          ? { filter: { case: "agentName" as const, value: opts.agentName } }
          : {}),
      });
      for (const group of page.groups) out.push(...group.chats);
      pageToken = page.nextPageToken;
    } while (pageToken);
  }
  return out.sort((a, b) =>
    Number((b.updatedAt?.seconds ?? 0n) - (a.updatedAt?.seconds ?? 0n)),
  );
}

/** The sidebar's chat list: grouped, filterable, paged, and refreshed when chats have activity. */
export class ChatHistory {
  groups = $state<Group[]>([]);
  filter = $state<Filter>({ kind: "all" });
  agents = $state<string[]>([]);
  hasMore = $state(false);
  loading = $state(false);
  failed = $state(false);
  loaded = $state(false);

  private token = "";
  private count = 0;
  private generation = 0;
  private timer: ReturnType<typeof setTimeout> | undefined;

  constructor(
    private client: ChatClient,
    private agentClient: Pick<typeof clients.agent, "listAgents">,
    private timeZone = browserTimeZone,
  ) {}

  /** First load; also reads the agent names for the filter. Safe to call from several components. */
  async init(): Promise<void> {
    if (this.loaded || this.loading) return;
    void this.loadAgents();
    await this.refresh();
  }

  private async loadAgents() {
    try {
      const res = await this.agentClient.listAgents({ pageSize: 200 });
      this.agents = res.agents.map((a) => a.name);
    } catch {
      // The filter then offers only All and Model chats.
    }
  }

  async setFilter(f: Filter): Promise<void> {
    this.filter = f;
    this.groups = [];
    this.count = 0;
    this.token = "";
    await this.refresh();
  }

  /** Reloads the pages already shown (at least one) and replaces the list. */
  async refresh(): Promise<void> {
    const generation = ++this.generation;
    const want = Math.max(this.count, 30);
    this.loading = true;
    try {
      let groups: Group[] = [];
      let token = "";
      let n = 0;
      do {
        const res = await this.client.listChats(
          request(this.filter, token, this.timeZone()),
        );
        groups = mergeGroups(groups, res.groups);
        n += res.groups.reduce((sum, g) => sum + g.chats.length, 0);
        token = res.nextPageToken;
      } while (token && n < want);
      if (generation !== this.generation) return; // a newer refresh or filter change superseded this one
      this.groups = groups;
      this.token = token;
      this.count = n;
      this.hasMore = !!token;
      this.failed = false;
      this.loaded = true;
    } catch (err) {
      if (redirectIfUnauthenticated(err)) return;
      if (generation === this.generation) this.failed = true;
    } finally {
      if (generation === this.generation) this.loading = false;
    }
  }

  /** Debounced refresh for chat activity (events arrive in bursts). */
  refreshSoon(delayMs = 1500): void {
    clearTimeout(this.timer);
    this.timer = setTimeout(() => void this.refresh(), delayMs);
  }

  async loadMore(): Promise<void> {
    if (!this.token || this.loading) return;
    const generation = this.generation;
    this.loading = true;
    try {
      const res = await this.client.listChats(
        request(this.filter, this.token, this.timeZone()),
      );
      if (generation !== this.generation) return;
      this.groups = mergeGroups(this.groups, res.groups);
      this.count += res.groups.reduce((sum, g) => sum + g.chats.length, 0);
      this.token = res.nextPageToken;
      this.hasMore = !!this.token;
    } catch (err) {
      if (!redirectIfUnauthenticated(err)) this.failed = true;
    } finally {
      this.loading = false;
    }
  }
}

/** The one list shared by the docked sidebar and the drawer. */
export const history = new ChatHistory(clients.chat, clients.agent);
