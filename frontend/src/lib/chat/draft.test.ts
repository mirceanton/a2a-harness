import { describe, expect, it } from "vitest";
import { setDraft, takeDraft } from "./draft.svelte";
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
});
