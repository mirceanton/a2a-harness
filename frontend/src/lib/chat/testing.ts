import { create } from "@bufbuild/protobuf";
import type { MessageInitShape } from "@bufbuild/protobuf";
import {
  ChatEventSchema,
  ChatSchema,
  GetChatResponseSchema,
  StreamChatResponseSchema,
  type ChatEvent,
  type GetChatResponse,
  type StreamChatResponse,
} from "../gen/harness/v1/chat_pb";

/** Test helpers: build proto messages and a controllable StreamChat. */

export function event(
  id: number,
  init: NonNullable<MessageInitShape<typeof ChatEventSchema>["event"]>,
) {
  return create(ChatEventSchema, { id: String(id), event: init });
}

export function snapshot(
  init: MessageInitShape<typeof GetChatResponseSchema> = {},
): GetChatResponse {
  return create(GetChatResponseSchema, {
    chat: create(ChatSchema, {
      id: "c1",
      title: "Test chat",
      targetLocked: true,
      target: { target: { case: "model", value: { modelId: "m" } } },
    }),
    ...init,
  });
}

/** An async stream the test pushes into, then ends or fails. */
export class Feed {
  private queue: (StreamChatResponse | Error | "end")[] = [];
  private waiter: (() => void) | undefined;

  push(...events: ChatEvent[]) {
    for (const e of events) {
      this.queue.push(create(StreamChatResponseSchema, { event: e }));
    }
    this.waiter?.();
  }
  keepalive() {
    this.queue.push(create(StreamChatResponseSchema, {}));
    this.waiter?.();
  }
  title(title: string) {
    this.queue.push(create(StreamChatResponseSchema, { title }));
    this.waiter?.();
  }
  fail(err: Error) {
    this.queue.push(err);
    this.waiter?.();
  }
  end() {
    this.queue.push("end");
    this.waiter?.();
  }

  async *[Symbol.asyncIterator](): AsyncGenerator<StreamChatResponse> {
    for (;;) {
      while (this.queue.length === 0) {
        await new Promise<void>((r) => (this.waiter = r));
      }
      const next = this.queue.shift()!;
      if (next === "end") return;
      if (next instanceof Error) throw next;
      yield next;
    }
  }
}
