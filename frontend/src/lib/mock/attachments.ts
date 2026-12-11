import { create } from "@bufbuild/protobuf";
import { AttachmentSchema, type Attachment } from "../gen/harness/v1/common_pb";

const uploads = new Map<string, { chatId: string; attachment: Attachment }>();

export function mockUploadAttachment(chatId: string, file: File): Attachment {
  const attachment = create(AttachmentSchema, {
    id: crypto.randomUUID(),
    name: file.name,
    contentType: file.type,
    sizeBytes: BigInt(file.size),
    downloadUrl: URL.createObjectURL(file),
  });
  uploads.set(attachment.id, { chatId, attachment });
  return attachment;
}

export function mockAttachment(chatId: string, id: string) {
  const upload = uploads.get(id);
  return upload?.chatId === chatId ? upload.attachment : undefined;
}
