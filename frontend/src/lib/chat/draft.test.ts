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
    attachments: [
      new File(["data"], "report.pdf", { type: "application/pdf" }),
    ],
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
    const taken = takeDraft();
    expect(taken).toMatchObject({ text: "hello" });
    expect(taken!.attachments).toHaveLength(1);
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

  it("recoverDraft from sessionStorage has lostAttachments=true", () => {
    setDraft(sampleDraft());
    takeDraft(); // drain module state AND clears sessionStorage

    // Simulate refresh: write directly to sessionStorage.
    sessionStorage.setItem(
      KEY,
      JSON.stringify({
        text: "hello from refresh",
        target: sampleDraft().target,
      }),
    );
    const recovered = recoverDraft();
    expect(recovered!.draft).toMatchObject({ text: "hello from refresh" });
    expect(recovered!.draft.attachments).toEqual([]);
    expect(recovered!.lostAttachments).toBe(true);
    expect(sessionStorage.getItem(KEY)).toBeNull(); // consumed
  });

  it("recoverDraft from module state has lostAttachments=false", () => {
    setDraft(sampleDraft());
    const recovered = recoverDraft();
    expect(recovered!.draft.text).toBe("hello");
    expect(recovered!.draft.attachments).toHaveLength(1);
    expect(recovered!.lostAttachments).toBe(false);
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
