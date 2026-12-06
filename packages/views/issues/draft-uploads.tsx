import { useDeleteAttachmentMutation, type Attachment } from "@baton/core";
import { markdownSource } from "@baton/editor/markdown-source";
import { useEffect, useRef, type MutableRefObject, type ReactNode } from "react";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { attachmentPath, isAttachmentImage } from "../shared/attachment-link";
import { DraftUploadList, DraftUploadPicker, useDraftUploads, type DraftFile } from "../shared/draft-uploads";

const escapeMarkdownName = (name: string) => name.replace(/[\\[\]`]/g, "\\$&");
const markdownLink = (file: Attachment) => `${isAttachmentImage(file) ? "!" : ""}[${escapeMarkdownName(file.filename)}](${attachmentPath(file.id)})`;

export function formatAttachmentInsertion(before: string, after: string, link: string): string {
  const belowRow = before.endsWith("\n");
  const beforeLine = before.slice(before.lastIndexOf("\n") + 1);
  const afterLine = after.split(/\r?\n/u, 1)[0] ?? "";
  if (!belowRow && (afterLine.trim() || !/(?:^|[^\\])(?:\\\\)*\|[ \t]*$/u.test(beforeLine))) return link;

  const source = belowRow ? before.replace(/\r?\n$/u, "") : before;
  let table = markdownSource.parse(source).children.at(-1);
  while (table?.type === "list" || table?.type === "listItem" || table?.type === "blockquote") {
    table = table.children.at(-1);
  }
  if (table?.type !== "table" || table.position?.end.offset !== source.length) return link;
  // GFM treats even a prose line without pipes as a row. Only contiguous pipe rows opt into block insertion.
  const rows = source.slice(table.position.start.offset).split(/\r?\n/u).slice(2);
  if (rows.some(row => !/(?:^|[^\\])(?:\\\\)*\|/u.test(row))) return link;
  if (belowRow) return "\n" + link;

  // The delimiter has no AST row. A table ending there still has its full-width header.
  const header = table.children[0];
  const lastRow = table.children.at(-1);
  if (!header || !lastRow || lastRow.children.length < header.children.length) return link;
  const needsBlankLine = after.trim() !== "" && !/^[ \t]*\r?\n[ \t]*\r?\n/u.test(after);
  return "\n\n" + link + (needsBlankLine ? "\n" : "");
}

export function DraftUploads({
  issueId, files, onChange, insert, removeLink, onRemoveStoredAttachment, disabled, compact = false, actions, initialFiles, addFilesRef,
}: {
  issueId: string;
  files: DraftFile[];
  onChange: React.Dispatch<React.SetStateAction<DraftFile[]>>;
  insert: (text: string) => void;
  removeLink: (text: string) => void;
  onRemoveStoredAttachment?: (id: string) => void;
  disabled: boolean;
  compact?: boolean;
  actions?: ReactNode;
  initialFiles?: readonly File[];
  addFilesRef?: MutableRefObject<((files: readonly File[]) => void) | null>;
}) {
  const api = useApi();
  const { id } = useWorkspace();
  const removeAttachment = useDeleteAttachmentMutation(api, id);
  const uploads = useDraftUploads(onChange, files.length, attachment => insert(markdownLink(attachment)));
  const queuedInitial = useRef(false);

  useEffect(() => {
    if (!addFilesRef) return;
    addFilesRef.current = uploads.addFiles;
    return () => {
      addFilesRef.current = null;
    };
  }, [addFilesRef, uploads.addFiles]);

  useEffect(() => {
    if (queuedInitial.current || !initialFiles?.length) return;
    queuedInitial.current = true;
    uploads.addFiles(initialFiles);
  }, [initialFiles, uploads]);

  function remove(row: DraftFile) {
    uploads.remove(row.key);
    if (row.attachment) {
      if (row.file) removeAttachment.mutate({ id: row.attachment.id, issueId });
      else onRemoveStoredAttachment?.(row.attachment.id);
      removeLink(markdownLink(row.attachment));
    }
  }

  const picker = <DraftUploadPicker compact={compact} disabled={disabled} addFiles={uploads.addFiles} />;
  const list = <DraftUploadList compact={compact} disabled={disabled} files={files} remove={remove} retry={uploads.start} />;

  if (compact) {
    return (
      <div className="grid gap-2">
        {list}
        <div className="flex flex-wrap items-center gap-2">
          {picker}
          {actions}
        </div>
      </div>
    );
  }

  return <div className="grid gap-2">
    {picker}
    {list}
  </div>;
}

export function initialDraftFiles(attachments: readonly Attachment[]): DraftFile[] {
  return attachments.map((attachment, key) => ({ attachment, key, name: attachment.filename }));
}
