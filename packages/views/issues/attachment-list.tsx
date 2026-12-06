import { attachmentPreviewKind, issueAttachmentsQueryOptions, type Attachment } from "@baton/core";
import { markdownSource } from "@baton/editor/markdown-source";
import { CopyButton } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useMemo, useState } from "react";
import { formatByteSize, t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { attachmentUrl, isAttachmentImage } from "../shared/attachment-link";
import { AttachmentPreviewButton, AttachmentPreviewDialog, type PreviewFile } from "../shared/attachment-preview-dialog";
import { ImageThumbnail } from "../shared/image-thumbnail";
import { LoadFeedback } from "../shared/load-feedback";
import { SidebarSection } from "./issue-section";

function AttachmentCopyButton({ href }: { href: string }) {
  return (
    <CopyButton
      iconOnly
      variant="ghost"
      size="sm"
      value={() => (/^https?:\/\//u.test(href) || typeof window === "undefined"
        ? href
        : new URL(href, window.location.origin).toString())}
      copyLabel={t("issueAttachmentCopyLink")}
      copiedLabel={t("issueAttachmentLinkCopied")}
      className="size-6! min-h-6! p-0! text-muted opacity-0 transition-opacity group-hover/att:opacity-100 focus-visible:opacity-100"
    />
  );
}

export function AttachmentList({ issueId, apiBase }: { issueId: string; apiBase: string }) {
  const api = useApi();
  const { id } = useWorkspace();
  const query = useQuery(issueAttachmentsQueryOptions(api, id, issueId));
  if (!query.isError && !query.data?.attachments.length && !query.data?.truncated) return null;
  return (
    <SidebarSection
      title={t("issueAttachments")}
      ariaLabel={t("issueAttachments")}
      count={query.data?.attachments.length}
      countWhenOpen
    >
      <LoadFeedback queries={[query]} />
      {query.data?.truncated && <p className="text-caption text-muted">{t("issueFilesTruncated")}</p>}
      {query.data && (query.data.attachments.length
        ? <AttachmentLinks files={query.data.attachments} apiBase={apiBase} showThumbnails showCopyLink />
        : <p className="text-muted">{t("issueFilesEmpty")}</p>)}
    </SidebarSection>
  );
}

export function AttachmentLinks({
  files,
  apiBase,
  compact = false,
  showThumbnails = false,
  showCopyLink = false,
}: {
  files: readonly Attachment[];
  apiBase: string;
  compact?: boolean;
  showThumbnails?: boolean;
  showCopyLink?: boolean;
}) {
  return <ul className={compact ? "grid gap-1 text-caption" : "grid gap-2"} aria-label={t("issueAttachments")}>
    {files.map(file => {
      const image = isAttachmentImage(file);
      const href = attachmentUrl(file.id, apiBase) + (image ? "" : "?download=1");
      return <li key={file.id} className="group/att flex min-w-0 items-center justify-between gap-2">
        <div className="flex min-w-0 items-center gap-2">
          {showThumbnails && image && (
            <img src={attachmentUrl(file.id, apiBase)} alt="" className="size-7 shrink-0 rounded-control border border-divider object-cover" />
          )}
          <a className="min-w-0 wrap-anywhere text-caption text-action underline" target="_blank" rel="noopener noreferrer" href={href}>
            {file.filename}
          </a>
        </div>
        <div className="flex shrink-0 items-center gap-1">
          <span className="shrink-0 text-caption tabular-nums text-muted">{formatByteSize(file.size)}</span>
          {!image && attachmentPreviewKind(file.filename) && <AttachmentPreviewButton file={file} apiBase={apiBase} className="size-6! text-muted" />}
          {showCopyLink && <AttachmentCopyButton href={href} />}
        </div>
      </li>;
    })}
  </ul>;
}

const attachmentImage = /^\/api\/attachments\/([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})$/iu;

type MarkdownNode = { type: string; url?: string; children?: MarkdownNode[] };

/** Lower-cased ids of the attachments that `body` renders as images. */
export function markdownImageAttachmentIds(body: string): Set<string> {
  const ids = new Set<string>();
  const visit = (node: MarkdownNode) => {
    const id = node.type === "image" && node.url ? attachmentImage.exec(node.url)?.[1] : undefined;
    if (id) ids.add(id.toLowerCase());
    node.children?.forEach(visit);
  };
  visit(markdownSource.parse(body) as MarkdownNode);
  return ids;
}

/** A comment's files: images not already shown in its body as thumbnails, then the other files as rows. */
export function CommentAttachments({ body, files, apiBase }: { body: string; files: readonly Attachment[]; apiBase: string }) {
  const [previewing, setPreviewing] = useState<PreviewFile>();
  const embedded = useMemo(() => markdownImageAttachmentIds(body), [body]);
  const images = files.filter(file => isAttachmentImage(file) && !embedded.has(file.id.toLowerCase()));
  const others = files.filter(file => !isAttachmentImage(file));
  return <>
    {images.length > 0 && <ul aria-label={t("commentImageAttachments")} className="flex flex-wrap gap-2">
      {images.map(file => <li key={file.id}>
        <ImageThumbnail layout="tile" src={attachmentUrl(file.id, apiBase)} alt={file.filename}
          onOpen={() => setPreviewing({ id: file.id, filename: file.filename, size: file.size, image: true })} />
      </li>)}
    </ul>}
    {others.length > 0 && <AttachmentLinks files={others} apiBase={apiBase} compact />}
    {previewing && <AttachmentPreviewDialog file={previewing} apiBase={apiBase} onClose={() => setPreviewing(undefined)} />}
  </>;
}
