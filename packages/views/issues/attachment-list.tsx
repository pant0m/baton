import { issueAttachmentsQueryOptions, type Attachment } from "@baton/core";
import { useQuery } from "@tanstack/react-query";
import { formatByteSize, t } from "../i18n";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { LoadFeedback } from "../shared/load-feedback";

import { attachmentUrl, isAttachmentImage } from "../shared/attachment-link";

export function AttachmentList({ issueId, apiBase }: { issueId: string; apiBase: string }) {
  const api = useApi();
  const { id } = useWorkspace();
  const query = useQuery(issueAttachmentsQueryOptions(api, id, issueId));
  if (!query.isError && !query.data?.attachments.length && !query.data?.truncated) return null;
  return <section aria-label={t("issueAttachments")} className="grid gap-2 border-t border-divider pt-4">
    <h2 className="text-control font-semibold tracking-wide text-muted">{t("issueAttachments")}</h2>
    <LoadFeedback queries={[query]} />
    {query.data?.truncated && <p className="text-caption text-muted">{t("issueFilesTruncated")}</p>}
    {query.data && (query.data.attachments.length
      ? <AttachmentLinks files={query.data.attachments} apiBase={apiBase} />
      : <p className="text-muted">{t("issueFilesEmpty")}</p>)}
  </section>;
}


export function AttachmentLinks({ files, apiBase, compact = false }: {
  files: readonly Attachment[]; apiBase: string; compact?: boolean;
}) {
  return <ul className={compact ? "grid gap-1 text-caption" : "grid gap-2"} aria-label={t("issueAttachments")}>
    {files.map(file => <li key={file.id} className="flex min-w-0 items-baseline justify-between gap-3">
      <a className="wrap-anywhere text-action underline" target="_blank" rel="noopener noreferrer"
        href={attachmentUrl(file.id, apiBase) + (isAttachmentImage(file) ? "" : "?download=1")}>
        {file.filename}
      </a>
      <span className="shrink-0 text-caption tabular-nums text-muted">{formatByteSize(file.size)}</span>
    </li>)}
  </ul>;
}
