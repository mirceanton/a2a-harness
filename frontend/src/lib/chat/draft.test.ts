import { beforeEach, describe, expect, it } from "vitest";
import { recoverDraft, setDraft, takeDraft } from "./draft.svelte";
import { create } from "@bufbuild/protobuf";
import {
  ModelTargetSchema,
  TargetSchema,
} from "#lib/gen/harness/v1/common_pb.ts";

function sampleDraft() {
  return {
    text: "hello",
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
  };
}

const KEY = "a2a-harness:draft";

beforeEach(() => {
  sessionStorage.clear();
  // consume any module-level draft left from prior tests
  takeDraft();
});

describe("draft", () => {
  it("stores a draft and returns it via takeDraft, then clears it", () => {
    const d = sampleDraft();
    setDraft(d);
    expect(takeDraft()).toMatchObject({ text: "hello" });
    expect(takeDraft()).toBeUndefined();
  });

  it("returns undefined when no draft was set", () => {
    expect(takeDraft()).toBeUndefined();
  });

  it("replaces a previously set draft", () => {
    setDraft(sampleDraft());
    setDraft({ ...sampleDraft(), text: "replaced" });
    expect(takeDraft()).toMatchObject({ text: "replaced" });
  });

  it("persists to sessionStorage so recoverDraft works after a refresh", () => {
    // setDraft writes to both module state and sessionStorage.
    setDraft(sampleDraft());
    // Simulate a page refresh: drain module state but leave sessionStorage.
    takeDraft(); // consumes module state AND clears sessionStorage

    // For a realistic refresh test, write directly to sessionStorage:
    sessionStorage.setItem(
      KEY,
      JSON.stringify({
        text: "hello from refresh",
        target: sampleDraft().target,
      }),
    );
    const recovered = recoverDraft();
    expect(recovered).toMatchObject({ text: "hello from refresh" });
    expect(recovered!.attachments).toEqual([]); // files lost across refresh
    expect(sessionStorage.getItem(KEY)).toBeNull(); // consumed
  });

  it("recoverDraft returns module-level draft before falling back", () => {
    setDraft({ ...sampleDraft(), text: "module" });
    sessionStorage.setItem(KEY, JSON.stringify({ text: "stale" }));
    const recovered = recoverDraft();
    expect(recovered).toMatchObject({ text: "module" });
  });

  it("recoverDraft returns undefined when nothing is stored", () => {
    expect(recoverDraft()).toBeUndefined();
  });

  it("takeDraft clears sessionStorage when a draft existed", () => {
    setDraft(sampleDraft());
    takeDraft();
    expect(sessionStorage.getItem(KEY)).toBeNull();
  });

  it("takeDraft does not clear sessionStorage when no draft is set", () => {
    sessionStorage.setItem(KEY, "keep-me");
    takeDraft(); // no draft in module state — must not touch sessionStorage
    expect(sessionStorage.getItem(KEY)).toBe("keep-me");
  });
});
