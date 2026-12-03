import { ApiError, type Attachment, type UploadProgress } from "@baton/core";
import { Button } from "@baton/ui";
import { useEffect, useRef, useState, type Dispatch, type Ref, type SetStateAction } from "react";
import { errorMessage } from "./error-message";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { attachmentUrl, isAttachmentImage } from "./attachment-link";

export type DraftFile = {
  key: number | string;
  name: string;
  file?: File;
  attachment?: Attachment;
  progress?: UploadProgress;
  busy?: boolean;
  error?: string;
};

export function useDraftUploads(
  onChange: Dispatch<SetStateAction<DraftFile[]>>,
  firstKey = 0,
  onUploaded?: (file: Attachment) => void,
) {
  const api = useApi();
  const [sequence] = useState(() => ({ next: firstKey }));
  const controllers = useRef(new Map<DraftFile["key"], AbortController>());

  useEffect(() => {
    const active = controllers.current;
    return () => {
      for (const controller of active.values()) controller.abort();
      active.clear();
    };
  }, []);

  const update = (key: DraftFile["key"], fields: Partial<DraftFile>) =>
    onChange(previous => previous.map(row => row.key === key ? { ...row, ...fields } : row));
  const removeRow = (key: DraftFile["key"]) => onChange(previous => previous.filter(row => row.key !== key));

  async function start(key: DraftFile["key"], file: File) {
    const controller = new AbortController();
    controllers.current.set(key, controller);
    update(key, { busy: true, error: undefined, progress: undefined });
    try {
      const attachment = await api.uploadAttachment(file, {
        signal: controller.signal, onProgress: progress => update(key, { progress }),
      });
      if (controller.signal.aborted) return;
      update(key, { attachment, busy: false });
      onUploaded?.(attachment);
    } catch (cause) {
      if (controller.signal.aborted) return;
      if (cause instanceof ApiError && cause.code === "aborted") removeRow(key);
      else update(key, { busy: false, error: errorMessage(cause) });
    } finally {
      controllers.current.delete(key);
    }
  }

  function addFiles(files: readonly File[]) {
    for (const file of files) {
      const key = sequence.next++;
      onChange(previous => [...previous, { key, name: file.name, file, busy: true }]);
      void start(key, file);
    }
  }

  function remove(key: DraftFile["key"]) {
    controllers.current.get(key)?.abort();
    removeRow(key);
  }

  return { addFiles, remove, start };
}

export function DraftUploadPicker({ compact, disabled, addFiles, inputRef, visuallyHidden = false }: {
  compact: boolean;
  disabled: boolean;
  addFiles: (files: File[]) => void;
  inputRef?: Ref<HTMLInputElement>;
  visuallyHidden?: boolean;
}) {
  return (
    <label className={visuallyHidden
      ? "sr-only"
      : compact
        ? "inline-flex min-h-7 w-fit cursor-pointer items-center rounded-control px-2 py-1 text-caption font-medium text-action transition-colors hover:bg-surface-subtle focus-within:outline-2 focus-within:outline-offset-2 focus-within:outline-action has-disabled:cursor-not-allowed has-disabled:opacity-60"
        : "w-fit cursor-pointer rounded-control px-2 py-2 font-medium text-action focus-within:outline-2 focus-within:outline-action has-disabled:opacity-60"
    }>
      {t("issueAttachFiles")}
      <input ref={inputRef} type="file" className="sr-only" multiple disabled={disabled} onChange={event => {
        addFiles(Array.from(event.target.files ?? []));
        event.target.value = "";
      }} />
    </label>
  );
}

export function DraftUploadList({ files, compact, disabled, apiBase, remove, retry }: {
  files: readonly DraftFile[];
  compact: boolean;
  disabled: boolean;
  apiBase?: string;
  remove: (row: DraftFile) => void;
  retry: (key: DraftFile["key"], file: File) => void;
}) {
  return files.length > 0 && <ul aria-label={t("issuePendingAttachments")} className={compact ? "grid gap-1.5" : "grid gap-2"}>
    {files.map(row => <li key={row.key} className={`grid gap-1 rounded-control border border-divider px-3 ${compact ? "py-1 text-caption" : ""}`}>
      <div className="flex items-center justify-between gap-2">
        <div className="flex min-w-0 items-center gap-2">
          {apiBase !== undefined && row.attachment && isAttachmentImage(row.attachment) && (
            <img src={attachmentUrl(row.attachment.id, apiBase)} alt="" className="size-8 rounded-control object-cover" />
          )}
          <span className="min-w-0 wrap-anywhere">{row.name}</span>
        </div>
        <div className="flex shrink-0 flex-wrap">
          {row.error && !row.attachment && row.file && <Button variant="ghost" size={compact ? "sm" : "md"} disabled={disabled}
            onClick={() => { if (row.file) retry(row.key, row.file); }}>{t("retry")}</Button>}
          <Button variant="ghost" size={compact ? "sm" : "md"} disabled={disabled} onClick={() => remove(row)}
            aria-label={t(row.busy ? "issueCancelNamedUpload" : "issueRemoveNamedAttachment", { name: row.name })}>
            {t(row.busy && !row.attachment ? "issueCancelUpload" : "issueRemoveAttachment")}
          </Button>
        </div>
      </div>
      {row.busy && !row.attachment && <progress className="mb-2 w-full accent-action" aria-label={row.name}
        value={row.progress?.total ? row.progress.loaded : undefined} max={row.progress?.total || undefined} />}
      {row.error && <p className="pb-2 text-caption text-error" role="alert">{row.error}</p>}
    </li>)}
  </ul>;
}
