import { ApiError, useDeleteAttachmentMutation, type Attachment, type UploadProgress } from "@baton/core";
import { Button } from "@baton/ui";
import { useEffect, useRef, useState } from "react";
import { errorMessage } from "../error-message";
import { t } from "../i18n";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { attachmentPath, isAttachmentImage } from "./attachment-list";

export const escapeMarkdownName = (name: string) => name.replace(/[\\[\]]/g, "\\$&");
const markdownLink = (file: Attachment) => `${isAttachmentImage(file) ? "!" : ""}[${escapeMarkdownName(file.filename)}](${attachmentPath(file.id)})`;

type DraftFile = {
  key: number;
  name: string;
  file?: File;
  attachment?: Attachment;
  progress?: UploadProgress;
  busy?: boolean;
  error?: string;
};

export function DraftUploads({ issueId, files, onChange, insert, removeLink, onRemoveStoredAttachment, disabled }: {
  issueId: string;
  files: DraftFile[];
  onChange: React.Dispatch<React.SetStateAction<DraftFile[]>>;
  insert: (text: string) => void;
  removeLink: (text: string) => void;
  onRemoveStoredAttachment?: (id: string) => void;
  disabled: boolean;
}) {
  const api = useApi();
  const { id } = useWorkspace();
  const removeAttachment = useDeleteAttachmentMutation(api, id);
  const [sequence] = useState(() => ({ next: files.length }));
  const controllers = useRef(new Map<number, AbortController>());

  useEffect(() => {
    const active = controllers.current;
    return () => {
      for (const controller of active.values()) controller.abort();
      active.clear();
    };
  }, []);

  const update = (key: number, fields: Partial<DraftFile>) =>
    onChange(previous => previous.map(row => row.key === key ? { ...row, ...fields } : row));
  const removeRow = (key: number) => onChange(previous => previous.filter(row => row.key !== key));

  async function start(key: number, file: File) {
    const controller = new AbortController();
    controllers.current.set(key, controller);
    update(key, { busy: true, error: undefined, progress: undefined });
    try {
      const attachment = await api.uploadAttachment(file, {
        signal: controller.signal, onProgress: progress => update(key, { progress }),
      });
      if (controller.signal.aborted) return;
      update(key, { attachment, busy: false });
      insert(markdownLink(attachment));
    } catch (cause) {
      if (controller.signal.aborted) return;
      if (cause instanceof ApiError && cause.code === "aborted") removeRow(key);
      else update(key, { busy: false, error: errorMessage(cause) });
    } finally {
      controllers.current.delete(key);
    }
  }

  async function remove(row: DraftFile) {
    const controller = controllers.current.get(row.key);
    if (controller) controller.abort();
    if (row.attachment && row.file) {
      update(row.key, { busy: true, error: undefined });
      try {
        await removeAttachment.mutateAsync({ id: row.attachment.id, issueId });
      } catch (cause) {
        update(row.key, { busy: false, error: errorMessage(cause) });
        return;
      }
    }
    if (row.attachment) {
      if (!row.file) onRemoveStoredAttachment?.(row.attachment.id);
      removeLink(markdownLink(row.attachment));
    }
    removeRow(row.key);
  }

  return <div className="grid gap-2">
    <label className="w-fit cursor-pointer rounded-control px-2 py-2 font-medium text-action
      focus-within:outline-2 focus-within:outline-action has-disabled:opacity-60">
      {t("issueAttachFiles")}
      <input type="file" className="sr-only" multiple disabled={disabled} onChange={event => {
        for (const file of Array.from(event.target.files ?? [])) {
          const key = sequence.next++;
          onChange(previous => [...previous, { key, name: file.name, file, busy: true }]);
          void start(key, file);
        }
        event.target.value = "";
      }} />
    </label>
    {files.length > 0 && <ul aria-label={t("issueDraftAttachments")} className="grid gap-2">
      {files.map(row => <li key={row.key} className="grid gap-1 rounded-control border border-divider px-3">
        <div className="flex items-center justify-between gap-2">
          <span className="min-w-0 wrap-anywhere">{row.name}</span>
          <div className="flex shrink-0 flex-wrap">
            {row.error && !row.attachment && row.file && <Button variant="ghost" disabled={disabled}
              onClick={() => { if (row.file) void start(row.key, row.file); }}>{t("retry")}</Button>}
            <Button variant="ghost" disabled={disabled || (row.busy && !!row.attachment)} onClick={() => { void remove(row); }}>
              {t(row.busy && !row.attachment ? "issueCancelUpload" : "issueRemoveAttachment")}
            </Button>
          </div>
        </div>
        {row.busy && !row.attachment && <progress className="mb-2 w-full accent-action" aria-label={row.name}
          value={row.progress?.total ? row.progress.loaded : undefined} max={row.progress?.total || undefined} />}
        {row.error && <p className="pb-2 text-caption text-error" role="alert">{row.error}</p>}
      </li>)}
    </ul>}
  </div>;
}

export function initialDraftFiles(attachments: readonly Attachment[]): DraftFile[] {
  return attachments.map((attachment, key) => ({ attachment, key, name: attachment.filename }));
}
