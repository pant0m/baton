import { ApiError, attachmentPreviewQueryOptions, attachmentTextQueryOptions, type AttachmentPreview } from "@baton/core";
import {
  buttonClassName, Callout, CopyButton, Dialog, DownloadIcon, EyeIcon, IconButton, SegmentedControl,
} from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useMemo, useState } from "react";
import { createPortal } from "react-dom";
import { formatByteSize, t } from "../i18n";
import { useApi } from "../platform/api-context";
import { attachmentUrl } from "./attachment-link";
import { delimitedTable, delimiterFor } from "./delimited-text";
import { LoadFeedback } from "./load-feedback";
import { TableExplorer } from "./table-explorer";

/** `image` opens the picture at full size instead of reading a text preview. */
export type PreviewFile = { id: string; filename: string; size?: number; image?: boolean };

const textEncoder = new TextEncoder();

/** Line-numbered, read-only source text. Lines do not wrap; the viewer scrolls instead. */
function TextPreview({ content, label }: { content: string; label: string }) {
  const lines = useMemo(() => {
    const split = content.split(/\r\n|\n|\r/u);
    if (split.length > 1 && split.at(-1) === "") split.pop();
    return split;
  }, [content]);
  return (
    <div role="region" aria-label={label} tabIndex={0}
      className="min-h-0 flex-1 overflow-auto rounded-panel bg-surface-subtle focus-visible:outline-2 focus-visible:outline-action">
      <div className="flex min-w-max font-mono text-caption leading-5">
        <pre aria-hidden="true" className="sticky left-0 shrink-0 border-e border-divider bg-surface-subtle px-3 py-2 text-right text-muted tabular-nums select-none">
          {lines.map((_, index) => index + 1).join("\n")}
        </pre>
        <pre className="px-3 py-2 text-ink">{lines.join("\n")}</pre>
      </div>
    </div>
  );
}

function CsvPreview({ preview }: { preview: AttachmentPreview }) {
  const [view, setView] = useState<"table" | "raw">("table");
  const table = useMemo(() => {
    const { header, rows } = delimitedTable(preview.content, delimiterFor(preview.filename));
    return {
      columns: header.map(label => ({ label: label.trim() })),
      rows: rows.map((texts, index) => ({ index, texts, cells: texts })),
    };
  }, [preview.content, preview.filename]);
  return (
    <>
      <SegmentedControl size="sm" label={t("attachmentPreviewViewAs")} value={view} onChange={setView} className="self-start"
        options={[{ value: "table", label: t("richMediaTableTitle") }, { value: "raw", label: t("attachmentPreviewRawView") }]} />
      {view === "table"
        ? <TableExplorer label={preview.filename} columns={table.columns} rows={table.rows} />
        : <TextPreview content={preview.content} label={preview.filename} />}
    </>
  );
}

/**
 * The start of a text, code, log or CSV attachment, with copy and download actions. The server returns the content
 * as JSON text, so markup in the file is shown as source and never rendered.
 */
export function AttachmentPreviewDialog({ file, apiBase, onClose }: { file: PreviewFile; apiBase: string; onClose: () => void }) {
  const api = useApi();
  const workspaceId = api.getWorkspaceId() ?? "";
  const query = useQuery({ ...attachmentPreviewQueryOptions(api, workspaceId, file.id), enabled: !file.image });
  const preview = query.data;
  // Loaded up front so the copy runs synchronously inside the click, as clipboard writes require.
  const fullText = useQuery({ ...attachmentTextQueryOptions(api, workspaceId, file.id), enabled: Boolean(preview?.truncated) });
  const shown = preview ? formatByteSize(textEncoder.encode(preview.content).length) : "";
  const partialCopy = Boolean(preview?.truncated) && fullText.isError;
  const size = preview?.size ?? file.size;
  const downloadUrl = `${attachmentUrl(file.id, apiBase)}?download=1`;
  const unsupported = query.error instanceof ApiError && query.error.code === "unsupported_media_type";

  return createPortal(
    <Dialog title={file.filename} size="xl" onClose={onClose} closeLabel={t("close")}
      header={
        <div className="flex min-w-0 items-baseline gap-2">
          <span className="truncate text-heading font-semibold tracking-tight">{file.filename}</span>
          {size !== undefined && <span className="shrink-0 text-caption text-muted tabular-nums">{formatByteSize(size)}</span>}
        </div>
      }
      headerActions={
        <>
          {!file.image && <CopyButton variant="secondary" size="sm" disabled={!preview || (preview.truncated && fullText.isPending)}
            value={() => fullText.data ?? preview?.content ?? ""}
            copyLabel={partialCopy ? t("attachmentPreviewCopyPartial", { shown }) : t("attachmentPreviewCopy")}
            copiedLabel={t("richMediaCopied")} />}
          <a href={downloadUrl} target="_blank" rel="noopener noreferrer" className={buttonClassName({ variant: "primary", size: "sm" })}>
            <DownloadIcon />
            {t("attachmentPreviewDownload")}
          </a>
        </>
      }>
      {file.image ? (
        <div className="min-h-0 flex-1 overflow-auto rounded-panel bg-surface-subtle">
          <img src={attachmentUrl(file.id, apiBase)} alt={file.filename} className="mx-auto max-w-none" />
        </div>
      ) : <div className="flex min-h-0 flex-1 flex-col gap-3">
        {unsupported
          ? <Callout tone="info">{t("attachmentPreviewUnsupported")}</Callout>
          : <LoadFeedback queries={[query]} />}
        {preview?.truncated && (
          <Callout tone="info">
            {t("attachmentPreviewTruncated", { shown, total: formatByteSize(preview.size) })}{" "}
            <a href={downloadUrl} target="_blank" rel="noopener noreferrer" className="font-medium underline">{t("attachmentPreviewDownloadFull")}</a>
          </Callout>
        )}
        {preview && (preview.kind === "csv"
          ? <CsvPreview preview={preview} />
          : <TextPreview content={preview.content} label={preview.filename} />)}
      </div>}
    </Dialog>,
    document.body,
  );
}

/** An icon button that previews a text attachment in a dialog. */
export function AttachmentPreviewButton({ file, apiBase, className = "" }: { file: PreviewFile; apiBase: string; className?: string }) {
  const [open, setOpen] = useState(false);
  const label = t("attachmentPreviewOpen", { name: file.filename });
  return (
    <>
      <IconButton size="sm" aria-label={label} title={label} onClick={() => setOpen(true)} className={className}>
        <EyeIcon />
      </IconButton>
      {open && <AttachmentPreviewDialog file={file} apiBase={apiBase} onClose={() => setOpen(false)} />}
    </>
  );
}
