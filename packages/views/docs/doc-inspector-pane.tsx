"use client";

import {
  paths,
  useDocRevisions,
  useRollbackDocMutation,
  type Agent,
  type DocDetail,
  type DocRevision,
  type Member,
} from "@baton/core";
import { Badge, Button, Callout, ConfirmDialog, prefersReducedMotion } from "@baton/ui";
import { lazy, Suspense, useEffect, useMemo, useRef, useState } from "react";
import { formatDateTimeShort, t } from "../i18n";
import { actorLabel } from "../issues/issue-display";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";
import { LoadFeedback } from "../shared/load-feedback";
import type { SelectionAnchor } from "./body-decorations";
import { DocRevisionPreviewDialog, docRevisionSummary } from "./doc-dialogs";

const DocDiscussionPanel = lazy(() => import("./doc-discussion-panel"));

function RevisionSource({ revision, slug }: { revision: DocRevision; slug: string }) {
  const source = revision.source;
  if (!source) return null;
  const label = t(source.kind === "issue" ? "docSourceIssue" : source.kind === "discussion" ? "docSourceDiscussion" : "docSourceChat");
  if (!source.id) return <span>{label}</span>;
  let href = paths.chat(slug, source.id, revision.run_id ? { runId: revision.run_id } : undefined);
  if (source.kind === "issue") href = paths.issue(slug, source.id);
  if (source.doc_id && source.thread_id) href = paths.doc(slug, source.doc_id) + "?thread=" + encodeURIComponent(source.thread_id);
  return <NavigationLink href={href}>{label} {source.label}</NavigationLink>;
}

export type DocInspectorTab = "outline" | "comments" | "history";

export function DocInspectorPane({
  doc,
  id,
  attached,
  edited,
  slug,
  members,
  membersTruncated,
  agents,
  activeTab, thread, draft,
  outline, onSelectThread, onStartDraft, onEndDraft,
  onAdoptedDoc,
}: {
  doc: DocDetail;
  id: string;
  attached?: ReadonlySet<string>;
  edited?: ReadonlySet<string>;
  slug: string;
  members: readonly Member[];
  membersTruncated?: boolean;
  agents?: readonly Agent[];
  activeTab: DocInspectorTab;
  thread?: { id: string };
  draft?: SelectionAnchor;
  outline: readonly {slug:string; line:number; text:string; level:number}[];
  onSelectThread?: (id: string | undefined) => void;
  onStartDraft: () => void;
  onEndDraft: (threadId?: string) => void;
  onAdoptedDoc?: (updated: DocDetail) => void;
}) {
  const api = useApi();
  const workspace = useWorkspace();

  const revisionsQuery = useDocRevisions(api, workspace.id, doc.id, { enabled: activeTab === "history" });
  const rollbackDoc = useRollbackDocMutation(api, workspace.id);

  const [previewRevision, setPreviewRevision] = useState<DocRevision>();
  const [confirmRollbackRevision, setConfirmRollbackRevision] = useState<number>();
  const [activeOutlineSlug, setActiveOutlineSlug] = useState<string | undefined>(() => outline[0]?.slug);

  const outlineScroller = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const box = outlineScroller.current;
    const current = box?.querySelector('[aria-current="location"]');
    if (!box || !current) return;
    const frame = box.getBoundingClientRect();
    const item = current.getBoundingClientRect();
    if (item.top < frame.top) box.scrollTop += item.top - frame.top;
    else if (item.bottom > frame.bottom) box.scrollTop += item.bottom - frame.bottom;
  }, [activeOutlineSlug, activeTab, outline]);

  const minOutlineLevel = useMemo(
    () => (outline.length > 0 ? Math.min(...outline.map((heading) => heading.level)) : 1),
    [outline],
  );

  useEffect(() => {
    if (activeTab !== "outline" || outline.length === 0) {
      return;
    }
    const updateActiveHeading = () => {
      let current = outline[0]!.slug;
      for (const heading of outline) {
        const el = document.getElementById(`doc-heading-${heading.slug}`);
        if (!el) continue;
        const rect = el.getBoundingClientRect();
        if (rect.height === 0 && rect.top === 0 && rect.bottom === 0) continue;
        if (rect.top <= 120) {
          current = heading.slug;
        }
      }
      setActiveOutlineSlug(current);
    };
    updateActiveHeading();
    window.addEventListener("scroll", updateActiveHeading, { passive: true, capture: true });
    return () => {
      window.removeEventListener("scroll", updateActiveHeading, true);
    };
  }, [activeTab, outline]);

  const revisions = useMemo(
    () => [...(revisionsQuery.data?.revisions ?? [])].sort((a, b) => b.revision - a.revision),
    [revisionsQuery.data?.revisions],
  );

  function requestRollback(targetRevision: number) {
    rollbackDoc.reset();
    setConfirmRollbackRevision(targetRevision);
  }

  function handleRollback(targetRevision: number) {
    rollbackDoc.reset();
    rollbackDoc.mutate(
      {
        id: doc.id,
        input: { targetRevision, expectedRevision: doc.revision },
      },
      {
        onSuccess: (rolledBack) => {
          setConfirmRollbackRevision(undefined);
          setPreviewRevision(undefined);
          onAdoptedDoc?.(rolledBack);
        },
      },
    );
  }

  return (
    <aside
      id={id}
      aria-label={t("docInspectorLabel")}
      className="flex max-h-full xl:max-h-[inherit] min-h-0 min-w-0 flex-col gap-3 rounded-panel border border-divider/80 bg-surface p-3.5 shadow-(--shadow-card)"
    >
      {activeTab === "outline" && (
        <div
          ref={outlineScroller}
          className="min-h-0 flex-1 overflow-y-auto"
        >
          {outline.length > 0 ? (
            <ul className="grid gap-0.5">
              {outline.map((heading) => {
                const isActive = (activeOutlineSlug ?? outline[0]?.slug) === heading.slug;
                return (
                  <li key={`${heading.slug}-${heading.line}`}>
                    <button
                      type="button"
                      aria-current={isActive ? "location" : undefined}
                      style={{ paddingLeft: `${(heading.level - minOutlineLevel) * 0.75 + 0.5}rem` }}
                      onClick={() => {
                        setActiveOutlineSlug(heading.slug);
                        const target = document.getElementById(`doc-heading-${heading.slug}`);
                        target?.scrollIntoView?.({ behavior: prefersReducedMotion() ? "auto" : "smooth", block: "start" });
                      }}
                      className={`flex w-full cursor-pointer items-center gap-2 rounded-control border-l-2 py-1.5 pr-2 text-left text-caption transition-colors ${
                        isActive
                          ? "border-action bg-info-surface/50 font-medium text-ink"
                          : "border-transparent text-ink/90 hover:bg-surface-subtle hover:text-ink"
                      }`}
                    >
                      <span className="shrink-0 font-mono text-[10px] text-muted">H{heading.level}</span>
                      <span className="min-w-0 flex-1 truncate">{heading.text}</span>
                    </button>
                  </li>
                );
              })}
            </ul>
          ) : (
            <p className="px-2 py-6 text-center text-caption text-muted">{t("docOutlineEmpty")}</p>
          )}
        </div>
      )}

      {activeTab === "comments" && <Suspense fallback={<p role="status" className="text-caption text-muted transition-opacity delay-150 duration-(--duration-overlay) ease-(--ease-out-quart) starting:opacity-0 motion-reduce:transition-none">{t("loading")}</p>}>
        <DocDiscussionPanel docId={doc.id} slug={slug} members={members} membersTruncated={membersTruncated} agents={agents}
          attached={attached} edited={edited} draft={draft} thread={thread} onSelectThread={onSelectThread} onStartDraft={onStartDraft} onEndDraft={onEndDraft} />
      </Suspense>}

      {activeTab === "history" && (
        <div
          className="grid min-h-0 flex-1 content-start gap-2.5 overflow-y-auto"
        >
          <div className="flex items-center justify-between gap-2">
            <NavigationLink
              href={`${paths.doc(slug, doc.id)}/history`}
              className="text-caption font-medium text-action no-underline! hover:underline!"
            >
              {t("docHistoryOpenFullPage")}
            </NavigationLink>
          </div>
          <LoadFeedback queries={[revisionsQuery]} />
          {rollbackDoc.isError && !previewRevision && confirmRollbackRevision === undefined && (
            <Callout tone="warning" role="alert">
              {errorMessage(rollbackDoc.error)}
            </Callout>
          )}
          {revisions.length > 0 ? (
            <ul className="grid gap-2">
              {revisions.map((rev) => {
                const isCurrent = rev.revision === doc.revision;
                const author = actorLabel(
                  { type: rev.authorType, id: rev.authorId },
                  members,
                  membersTruncated,
                  agents,
                );
                return (
                  <li
                    key={rev.id}
                    className="grid gap-1.5 rounded-control border border-divider bg-surface-subtle/40 p-2.5 text-caption"
                  >
                    <div className="flex flex-wrap items-center justify-between gap-1.5">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <Badge tone={isCurrent ? "success" : "info"}>
                          {t("docRevisionBadge", { revision: rev.revision })}
                        </Badge>
                        {rev.group_revision && rev.group_revision !== rev.revision && <span>{t("docGroupRange", { first: rev.group_revision, last: rev.revision })}</span>}
                        <RevisionSource revision={rev} slug={slug} />
                        {isCurrent && <Badge tone="neutral">{t("docHistoryCurrentBadge")}</Badge>}
                      </div>
                      <span className="text-dense text-muted">{formatDateTimeShort(rev.createdAt)}</span>
                    </div>

                    <p className="text-dense text-muted">{author}</p>
                    <p className="text-ink wrap-anywhere">{docRevisionSummary(rev, revisions)}</p>

                    <div className="flex flex-wrap items-center gap-1.5 pt-0.5">
                      <Button
                        variant="secondary"
                        size="sm"
                        onClick={() => {
                          rollbackDoc.reset();
                          setPreviewRevision(rev);
                        }}
                      >
                        {t("docHistoryPreviewAction")}
                      </Button>
                      {!isCurrent && !doc.archivedAt && (
                        <Button
                          variant="ghost"
                          size="sm"
                          loading={rollbackDoc.isPending && rollbackDoc.variables?.input.targetRevision === rev.revision}
                          disabled={rollbackDoc.isPending}
                          onClick={() => requestRollback(rev.revision)}
                        >
                          {t("docHistoryRollbackAction", { revision: rev.revision })}
                        </Button>
                      )}
                    </div>
                  </li>
                );
              })}
            </ul>
          ) : (
            revisionsQuery.isSuccess && (
              <p className="px-2 py-6 text-center text-caption text-muted">{t("docHistoryEmpty")}</p>
            )
          )}
        </div>
      )}

      {previewRevision && (
        <DocRevisionPreviewDialog
          revision={previewRevision}
          revisions={revisions}
          currentDoc={doc}
          pendingRollback={rollbackDoc.isPending}
          rollbackError={rollbackDoc.isError && confirmRollbackRevision === undefined ? errorMessage(rollbackDoc.error) : undefined}
          onRollback={requestRollback}
          onClose={() => setPreviewRevision(undefined)}
        />
      )}

      {confirmRollbackRevision !== undefined && (
        <ConfirmDialog
          title={t("docRollbackConfirmTitle", { revision: confirmRollbackRevision })}
          cancelLabel={t("cancel")}
          pending={rollbackDoc.isPending}
          error={rollbackDoc.isError ? errorMessage(rollbackDoc.error) : undefined}
          onClose={() => {
            rollbackDoc.reset();
            setConfirmRollbackRevision(undefined);
          }}
          onConfirm={() => handleRollback(confirmRollbackRevision)}
        >
          {t("docRollbackConfirmBody", { revision: confirmRollbackRevision })}
        </ConfirmDialog>
      )}
    </aside>
  );
}
