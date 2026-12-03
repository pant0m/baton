import type { Attachment } from "@baton/core";

const inlineImages = new Set(["image/png", "image/jpeg", "image/gif", "image/webp"]);

export function attachmentPath(id: string) {
  return `/api/attachments/${encodeURIComponent(id)}`;
}

export function attachmentUrl(id: string, apiBase = "") {
  return apiBase.replace(/\/+$/, "") + attachmentPath(id);
}

export function isAttachmentImage(file: Attachment) {
  return inlineImages.has(file.contentType);
}
