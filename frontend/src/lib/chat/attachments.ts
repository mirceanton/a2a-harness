import type { MessageInitShape } from "@bufbuild/protobuf";
import { MOCK_API } from "#lib/api/clients.ts";
import type { PartSchema } from "#lib/gen/harness/v1/common_pb.ts";
import { mockUploadAttachment } from "#lib/mock/attachments.ts";

/** Upload every file before sending a turn; an upload failure leaves the draft intact. */
export async function messageParts(
  chatId: string,
  text: string,
  files: File[],
): Promise<MessageInitShape<typeof PartSchema>[]> {
  const parts: MessageInitShape<typeof PartSchema>[] = [];
  if (text) parts.push({ content: { case: "text", value: text } });
  for (const file of files) {
    const attachment = MOCK_API
      ? mockUploadAttachment(chatId, file)
      : await uploadAttachment(chatId, file);
    parts.push({ content: { case: "file", value: { id: attachment.id } } });
  }
  return parts;
}

async function uploadAttachment(chatId: string, file: File) {
  const form = new FormData();
  form.append("thread_id", chatId);
  form.append("file", file);
  const res = await fetch("/api/attachments", { method: "POST", body: form });
  if (!res.ok) {
    const message = (await res.text()).trim();
    throw new Error(
      `Couldn't upload ${file.name}: ${message || res.statusText}`,
    );
  }
  return (await res.json()) as { id: string };
}
