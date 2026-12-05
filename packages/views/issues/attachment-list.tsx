import { attachmentPreviewKind, issueAttachmentsQueryOptions, type Attachment } from "@baton/core";
import { CopyButton } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { formatByteSize, t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { attachmentUrl, isAttachmentImage } from "../shared/attachment-link";
import { AttachmentPreviewButton } from "../shared/attachment-preview-dialog";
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
