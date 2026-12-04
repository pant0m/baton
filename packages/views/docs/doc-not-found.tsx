"use client";

import { paths, readDocDrafts, type StoredDocDraft } from "@baton/core";
import { CopyButton } from "@baton/ui";
import { useMemo } from "react";
import { t } from "../i18n";
import { useAuth } from "../platform/auth-context";
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";

function formatDraftSnapshot(draft: StoredDocDraft): string {
  return [draft.title, draft.content].filter(Boolean).join("\n\n");
}

export function DocNotFound({
  slug,
  docId,
  className = "",
}: {
  slug: string;
  docId?: string;
  className?: string;
}) {
  const workspace = useWorkspace();
  const account = useAuth().me.user.id;

  const drafts = useMemo(() => {
    if (!docId) return [];
    try {
      return readDocDrafts(localStorage, [workspace.id, account, docId].join("/"));
    } catch {
      return [];
    }
  }, [account, docId, workspace.id]);

  return (
    <div
      className={`grid justify-items-start gap-3 rounded-panel border border-divider bg-surface p-6 ${className}`.trim()}
    >
      <h1 className="text-title font-semibold tracking-tight">{t("docsNotFound")}</h1>
      <NavigationLink href={paths.docs(slug)}>{t("docsBackToIndex")}</NavigationLink>
      {drafts.length > 0 && (
        <div className="grid w-full gap-3 pt-2">
          {drafts.map((draft, index) => {
            const snapshot = formatDraftSnapshot(draft);
            return (
              <details
                open
                key={`${draft.revision}-${index}`}
                className="grid gap-2 rounded-control border border-divider bg-canvas p-3"
              >
                <summary className="cursor-pointer text-caption font-medium text-ink">
                  {t("docNotFoundDraftHeading")}
                </summary>
                <div className="mt-2 grid gap-2">
                  <textarea
                    readOnly
                    rows={6}
                    aria-label={t("docNotFoundDraftHeading")}
                    value={snapshot}
                    className="w-full resize-y rounded-control border border-divider bg-surface p-2.5 font-mono text-caption text-ink outline-none"
                  />
                  <div>
                    <CopyButton
                      size="sm"
                      variant="secondary"
                      value={snapshot}
                      copyLabel={t("docCopyLocalDraft")}
                      copiedLabel={t("docCopied")}
                      failedLabel={t("docCopyFailed")}
                    />
                  </div>
                </div>
              </details>
            );
          })}
        </div>
      )}
    </div>
  );
}
