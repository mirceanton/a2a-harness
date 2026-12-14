import type { Attachment } from "../gen/harness/v1/common_pb";
import { MOCK_API } from "../api/clients";
import { mockAttachment } from "../mock/attachments";

export interface Selection {
  file: Attachment;
  opener: HTMLButtonElement;
}

// Only server-issued attachment routes, scoped to the current view. Never
// follow arbitrary message URLs, including other same-origin API endpoints.
export function available(file: Attachment, chatId: string, shareId?: string) {
  if (file.expired || !/^[\w-]+$/.test(file.id)) return false;
  if (shareId !== undefined)
    return (
      /^[\w-]+$/.test(shareId) &&
      file.downloadUrl === `/api/shares/${shareId}/attachments/${file.id}`
    );
  return (
    file.downloadUrl === `/api/attachments/${file.id}` ||
    (MOCK_API &&
      mockAttachment(chatId, file.id)?.downloadUrl === file.downloadUrl)
  );
}

type Preview = { text: string } | { image: Blob } | { error: string };
const tooLarge = {
  error: "This file is too large to preview. Download it to view it.",
};

export async function loadPreview(
  file: Attachment,
  signal: AbortSignal,
): Promise<Preview> {
  const type = file.contentType.split(";")[0].trim().toLowerCase();
  const image = /^image\/(png|jpeg|gif|webp)$/.test(type);
  const text =
    /^(text\/(plain|csv|markdown|tab-separated-values)|application\/json)$/.test(
      type,
    ) ||
    ((!type || type === "application/octet-stream") &&
      /\.(txt|log|csv|tsv|md|json)$/i.test(file.name));
  if (!image && !text)
    return {
      error:
        "Preview isn’t supported for this file type. Download it to view it.",
    };
  const limit = image ? 10 * 1024 * 1024 : 512 * 1024;
  if (file.sizeBytes > limit) return tooLarge;
  const response = await fetch(file.downloadUrl, {
    signal,
    redirect: "error",
    mode: "same-origin",
    cache: "no-store",
  });
  if (response.status === 410) return { error: "This file has expired." };
  if (!response.ok || !response.body) throw new Error("File unavailable");
  // Bound actual bytes, even without a trustworthy Content-Length.
  const reader = response.body.getReader();
  const chunks: BlobPart[] = [];
  let size = 0;
  while (true) {
    const { value, done } = await reader.read();
    if (done) break;
    size += value.byteLength;
    if (size > limit) {
      await reader.cancel();
      return tooLarge;
    }
    chunks.push(value);
  }
  const blob = new Blob(chunks, { type });
  if (image) return { image: blob };
  const content = new TextDecoder("utf-8", { fatal: true }).decode(
    await blob.arrayBuffer(),
  );
  if (content.includes("\0"))
    return { error: "Binary content can’t be previewed as text." };
  return { text: content };
}
