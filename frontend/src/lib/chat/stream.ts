import type { Client } from "@connectrpc/connect";
import { redirectIfUnauthenticated } from "../auth/guard";
import type { ChatEvent, ChatService } from "../gen/harness/v1/chat_pb";
import type { ChatStore } from "./store.svelte";

export type ChatClient = Client<typeof ChatService>;

export interface FollowOptions {
  client: ChatClient;
  chatId: string;
  store: ChatStore;
  signal: AbortSignal;
  /** Called after events were applied (the history list refreshes on it). */
  onActivity?: (event: ChatEvent) => void;
  onTitle?: (title: string) => void;
  /** Called when the connection is lost (true) or restored (false). */
  onConnection?: (lost: boolean) => void;
  /** Milliseconds to wait before retry n (0-based). */
  backoff?: (n: number) => number;
  sleep?: (ms: number, signal: AbortSignal) => Promise<void>;
}

const defaultBackoff = (n: number) => Math.min(1000 * 2 ** n, 30_000);

function defaultSleep(ms: number, signal: AbortSignal): Promise<void> {
  return new Promise((resolve) => {
    const t = setTimeout(resolve, ms);
    signal.addEventListener(
      "abort",
      () => {
        clearTimeout(t);
        resolve();
      },
      { once: true },
    );
  });
}

/**
 * Follows a chat's events from the store's cursor until the signal aborts. A broken or ended stream is
 * retried with backoff from the last applied event, so nothing repeats and nothing is skipped.
 * Titles update independently of the cursor. Unauthenticated sends the browser to login.
 */
export async function followChat(o: FollowOptions): Promise<void> {
  const backoff = o.backoff ?? defaultBackoff;
  const sleep = o.sleep ?? defaultSleep;
  let attempt = 0;
  while (!o.signal.aborted) {
    try {
      const stream = o.client.streamChat(
        { chatId: o.chatId, afterEventId: o.store.cursor },
        { signal: o.signal },
      );
      for await (const res of stream) {
        if (attempt > 0) o.onConnection?.(false);
        attempt = 0;
        if (res.title) o.onTitle?.(res.title);
        if (!res.event) continue;
        if (o.store.apply(res.event)) o.onActivity?.(res.event);
      }
    } catch (err) {
      if (o.signal.aborted) return;
      if (redirectIfUnauthenticated(err)) return;
      o.onConnection?.(true);
    }
    if (o.signal.aborted) return;
    if (attempt === 0 && !o.store.cursor) o.onConnection?.(true);
    await sleep(backoff(attempt++), o.signal);
  }
}
