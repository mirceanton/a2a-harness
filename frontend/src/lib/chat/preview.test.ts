import { create } from "@bufbuild/protobuf";
import { afterEach, expect, it, vi } from "vitest";
import { AttachmentSchema } from "../gen/harness/v1/common_pb";
import { available, loadPreview } from "./preview";

afterEach(() => vi.restoreAllMocks());

it("keeps share grants separate from other shares and the owner's route", () => {
  const file = create(AttachmentSchema, {
    id: "a",
    downloadUrl: "/api/shares/s/attachments/a",
  });
  expect(available(file, "", "s")).toBe(true);
  expect(available(file, "", "other")).toBe(false);
  expect(available(file, "owner-chat")).toBe(false);
  file.downloadUrl = "/api/attachments/a";
  expect(available(file, "", "s")).toBe(false);
  file.id = "../admin";
  file.downloadUrl = "/api/attachments/../admin";
  expect(available(file, "owner-chat")).toBe(false);
});

it("limits actual bytes even when metadata understates the size", async () => {
  vi.spyOn(globalThis, "fetch").mockResolvedValue(
    new Response(new Uint8Array(512 * 1024 + 1)),
  );
  const file = create(AttachmentSchema, {
    id: "a",
    downloadUrl: "/api/attachments/a",
    contentType: "text/plain",
    sizeBytes: 2n,
  });
  expect(await loadPreview(file, new AbortController().signal)).toEqual({
    error: expect.stringContaining("too large"),
  });
});
