import type { MessageInitShape } from "@bufbuild/protobuf";
import {
  ChatGroup,
  type Chat,
  type ListChatsRequestSchema,
} from "../gen/harness/v1/chat_pb";

export interface Group {
  group: ChatGroup;
  chats: Chat[];
}

export type Filter =
  | { kind: "all" }
  | { kind: "models" }
  | { kind: "agent"; name: string }
  | { kind: "archived" };

const ORDER = [
  ChatGroup.TODAY,
  ChatGroup.YESTERDAY,
  ChatGroup.THIS_WEEK,
  ChatGroup.EARLIER,
];

export const GROUP_LABELS: Record<number, string> = {
  [ChatGroup.TODAY]: "Today",
  [ChatGroup.YESTERDAY]: "Yesterday",
  [ChatGroup.THIS_WEEK]: "This week",
  [ChatGroup.EARLIER]: "Earlier",
};

/**
 * Appends a page to the groups loaded so far. A date group can continue on the next page, so groups
 * with the same bucket are merged (keeping order), and a chat that moved between pages is not repeated.
 */
export function mergeGroups(have: Group[], page: Group[]): Group[] {
  const byGroup = new Map<ChatGroup, Chat[]>();
  const seen = new Set<string>();
  for (const g of [...have, ...page]) {
    const list = byGroup.get(g.group) ?? [];
    for (const c of g.chats) {
      if (seen.has(c.id)) continue;
      seen.add(c.id);
      list.push(c);
    }
    byGroup.set(g.group, list);
  }
  return ORDER.filter((g) => byGroup.get(g)?.length).map((g) => ({
    group: g,
    chats: byGroup.get(g) ?? [],
  }));
}

export function request(
  filter: Filter,
  pageToken: string,
  timeZone: string,
  pageSize = 30,
): MessageInitShape<typeof ListChatsRequestSchema> {
  const r: MessageInitShape<typeof ListChatsRequestSchema> = {
    pageSize,
    pageToken,
    timeZone,
  };
  if (filter.kind === "models") r.filter = { case: "modelChats", value: true };
  if (filter.kind === "agent")
    r.filter = { case: "agentName", value: filter.name };
  if (filter.kind === "archived") r.archived = true;
  return r;
}
