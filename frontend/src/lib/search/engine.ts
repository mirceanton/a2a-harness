/**
 * Chat search (⌘K): keyword search over titles, agents and message text,
 * including archived chats, plus opt-in in-browser semantic search.
 * The index is built client-side from ListChats + GetChat; nothing is sent
 * anywhere for semantic search — the model runs in this browser.
 */
import { clients } from "#lib/api/clients.ts";
import { ArchiveFilter } from "#lib/gen/harness/v1/chat_pb.ts";
import { browserTimeZone } from "#lib/chat/history.svelte.ts";

export interface IndexedChat {
  id: string;
  title: string;
  agentName: string;
  archived: boolean;
  /** Unix seconds, for ordering the empty-query "recent chats" list. */
  updatedAt: number;
  messages: { id: string; text: string }[];
}

export interface KeywordHit {
  chat: IndexedChat;
  /** First message containing every term, or -1 when only title/agent matched. */
  messageIndex: number;
}

export function chatAgentName(chat: {
  target?: { target: { case?: string; value?: unknown } };
}): string {
  const t = chat.target?.target;
  if (t?.case === "agent") return (t.value as { name: string }).name;
  return "Model chat";
}

/** Text parts of a message, joined; non-text parts contribute nothing. */
export function messageText(message: {
  parts: { content: { case?: string; value?: unknown } }[];
}): string {
  return message.parts
    .map((p) => (p.content.case === "text" ? (p.content.value as string) : ""))
    .join("");
}

async function buildIndex(): Promise<IndexedChat[]> {
  const chats: IndexedChat[] = [];
  let pageToken = "";
  do {
    const page = await clients.chat.listChats({
      pageSize: 100,
      pageToken,
      timeZone: browserTimeZone(),
      archiveFilter: ArchiveFilter.ALL,
    });
    for (const group of page.groups) {
      for (const chat of group.chats) {
        chats.push({
          id: chat.id,
          title: chat.title || "New chat",
          agentName: chatAgentName(chat),
          archived: chat.archived,
          updatedAt: Number(chat.updatedAt?.seconds ?? 0n),
          messages: [],
        });
      }
    }
    pageToken = page.nextPageToken;
  } while (pageToken);

  // Fetch message text in small concurrent batches; a chat that fails to
  // load stays searchable by title and agent.
  const queue = [...chats];
  const workers = Array.from(
    { length: Math.min(6, queue.length) },
    async () => {
      for (let chat = queue.shift(); chat; chat = queue.shift()) {
        try {
          const res = await clients.chat.getChat({ chatId: chat.id });
          chat.messages = res.messages
            .map((m) => ({ id: m.id, text: messageText(m) }))
            .filter((m) => m.text.trim());
        } catch {
          // keep the title-only entry
        }
      }
    },
  );
  await Promise.all(workers);
  return chats;
}

let indexPromise: Promise<IndexedChat[]> | undefined;
let indexedAt = 0;
const INDEX_TTL_MS = 60_000;

/** Shared index, refreshed at most once a minute; invalidated by chat edits. */
export function getIndex(): Promise<IndexedChat[]> {
  if (!indexPromise || Date.now() - indexedAt > INDEX_TTL_MS) {
    indexedAt = Date.now();
    indexPromise = buildIndex().catch((e) => {
      indexPromise = undefined;
      throw e;
    });
  }
  return indexPromise;
}

export function invalidateIndex(): void {
  indexPromise = undefined;
}

/** AND-of-terms keyword search; empty query lists recent active chats. */
export function keywordSearch(
  chats: IndexedChat[],
  query: string,
): KeywordHit[] {
  const terms = query.toLowerCase().trim().split(/\s+/).filter(Boolean);
  if (!terms.length) {
    return chats
      .filter((c) => !c.archived)
      .sort((a, b) => b.updatedAt - a.updatedAt)
      .slice(0, 6)
      .map((chat) => ({ chat, messageIndex: -1 }));
  }
  const hits: KeywordHit[] = [];
  for (const chat of chats) {
    const haystack = [
      chat.title,
      chat.agentName,
      ...chat.messages.map((m) => m.text),
    ]
      .join(" ")
      .toLowerCase();
    if (!terms.every((t) => haystack.includes(t))) continue;
    const messageIndex = chat.messages.findIndex((m) =>
      terms.every((t) => m.text.toLowerCase().includes(t)),
    );
    hits.push({ chat, messageIndex });
  }
  return hits;
}

// ---- Semantic search (opt-in) ----

type Embedder = (
  texts: string | string[],
  options: { pooling: "mean"; normalize: boolean },
) => Promise<{ dims: number[]; data: Float32Array }>;

let modelPromise: Promise<Embedder> | undefined;
const embeddings = new Map<string, Float32Array>();
let queue: Promise<unknown> = Promise.resolve();

function getModel(): Promise<Embedder> {
  modelPromise ??= import("@huggingface/transformers")
    .then(async ({ env, pipeline }) => {
      env.allowLocalModels = false;
      if (env.backends.onnx.wasm) env.backends.onnx.wasm.numThreads = 1;
      const extractor = await pipeline(
        "feature-extraction",
        "Xenova/all-MiniLM-L6-v2",
        { device: "wasm", dtype: "q8" },
      );
      // Adapt the pipeline's Tensor to the plain shape the search uses.
      const embed: Embedder = async (texts, options) => {
        const output = await extractor(texts, options);
        return { dims: output.dims, data: output.data as Float32Array };
      };
      return embed;
    })
    .catch((e) => {
      modelPromise = undefined;
      throw e;
    });
  return modelPromise;
}

export interface SemanticHit {
  chat: IndexedChat;
  messageIndex: number;
  similarity: number;
}

/**
 * Best-matching message per chat by cosine similarity (normalized vectors),
 * threshold 0.32, top 5. Serialized through a queue so rapid queries never
 * run the model twice at once; isCurrent() cancels stale work.
 */
export function semanticSearch(
  query: string,
  chats: IndexedChat[],
  isCurrent: () => boolean,
): Promise<SemanticHit[]> {
  const search = queue.then(async () => {
    if (!isCurrent()) return [];
    const embed = await getModel();
    if (!isCurrent()) return [];
    const options = { pooling: "mean" as const, normalize: true };
    const texts = new Set(chats.flatMap((c) => c.messages.map((m) => m.text)));
    const missing = [...texts].filter((t) => !embeddings.has(t));
    if (missing.length) {
      const { dims, data } = await embed(missing, options);
      missing.forEach((text, i) => {
        embeddings.set(text, data.slice(i * dims[1], (i + 1) * dims[1]));
      });
    }
    if (!isCurrent()) return [];
    const { data: queryVector } = await embed(query, options);
    return chats
      .flatMap((chat) => {
        let best: SemanticHit | undefined;
        chat.messages.forEach(({ text }, index) => {
          const vector = embeddings.get(text);
          if (!vector) return;
          const similarity = vector.reduce(
            (sum, component, i) => sum + component * queryVector[i],
            0,
          );
          if (similarity >= 0.32 && (!best || similarity > best.similarity)) {
            best = { chat, messageIndex: index, similarity };
          }
        });
        return best ? [best] : [];
      })
      .sort((a, b) => b.similarity - a.similarity)
      .slice(0, 5);
  });
  queue = search.catch(() => {});
  return search;
}
