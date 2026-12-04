"use client";

import { useDeleteChatDraftAttachment, type Attachment } from "@baton/core";
import { useState } from "react";
import { formatByteSize, t } from "../i18n";
import { useApi, useOptionalApi } from "../platform/api-context";
import { attachmentUrl, isAttachmentImage } from "../shared/attachment-link";
import { useDraftUploads, type DraftFile } from "../shared/draft-uploads";
import { errorMessage } from "../shared/error-message";

export function useChatDraftUploads(workspaceId: string, chatId: string, restored: readonly Attachment[]) {
  const api = useApi();
  const [local, setLocal] = useState<DraftFile[]>([]);
  const uploads = useDraftUploads(setLocal);
  const deletion = useDeleteChatDraftAttachment(api, workspaceId, chatId);
  const files = [
    ...restored.map(attachment => ({ key: attachment.id, name: attachment.filename, attachment })),
    ...local,
  ];
  return {
    files,
    ids: files.flatMap(row => row.attachment ? [row.attachment.id] : []),
    blocked: deletion.isPending || local.some(file => file.busy || !file.attachment),
    removing: deletion.isPending,
    removeError: deletion.error ? errorMessage(deletion.error) : undefined,
    add: uploads.addFiles,
    retry: uploads.start,
    clear: () => setLocal([]),
    remove(row: DraftFile) {
      if (!row.attachment) {
        uploads.remove(row.key);
        return;
      }
      void deletion.mutateAsync(row.attachment.id).then(() => uploads.remove(row.key)).catch(() => undefined);
    },
  };
}

export function ChatMessageAttachments({ files }: { files: readonly Attachment[] }) {
  const baseUrl = useOptionalApi()?.baseUrl;
  if (!files.length) return null;
  return (
    <ul aria-label={t("chatMessageAttachments")} className="flex min-w-0 flex-wrap gap-2">
      {files.map(file => {
        const url = attachmentUrl(file.id, baseUrl);
        const image = isAttachmentImage(file);
        return (
          <li key={file.id} className="min-w-0 max-w-full">
            <a href={image ? url : url + "?download=1"} target="_blank" rel="noopener noreferrer"
              className="grid gap-1 rounded-control border border-divider bg-surface px-2 py-1.5 text-caption text-action hover:underline">
              {image && <img src={url} alt={file.filename} loading="lazy" className="max-h-40 w-auto max-w-full rounded-control object-contain" />}
              <span className="wrap-anywhere">{file.filename} <span className="text-muted">{formatByteSize(file.size)}</span></span>
            </a>
          </li>
        );
      })}
    </ul>
  );
}
