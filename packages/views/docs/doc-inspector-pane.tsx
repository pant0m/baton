"use client";

import {
  paths,
  useDeleteDocCommentMutation,
  useDocComments,
  useDocRevisions,
  useRollbackDocMutation,
  useUpdateDocCommentMutation,
  type Agent,
  type DocDetail,
  type DocRevision,
  type Member,
} from "@baton/core";
import { Badge, Button, Callout, ConfirmDialog } from "@baton/ui";
import { useEffect, useMemo, useState } from "react";
import { formatDateTimeShort, t } from "../i18n";
import { actorLabel } from "../issues/issue-display";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";
import { LoadFeedback } from "../shared/load-feedback";
import { Markdown } from "../shared/markdown";
import { DocCommentComposer } from "./doc-comment-composer";
import { DocRevisionPreviewDialog, docRevisionSummary } from "./doc-dialogs";
import { DocThreadRunStatus } from "./doc-thread-run-status";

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
  attached,
  slug,
  members,
  membersTruncated,
  agents,
  activeTab, threadId,
  outline, onComment,
  onAdoptedDoc,
}: {
  doc: DocDetail;
  attached?: ReadonlySet<string>;
  slug: string;
  members: readonly Member[];
  membersTruncated?: boolean;
  agents?: readonly Agent[];
  activeTab: DocInspectorTab;
  threadId?: string | null;
  outline: readonly {slug:string; line:number; text:string; level:number}[];
  onComment: () => void;
  onAdoptedDoc?: (updated: DocDetail) => void;
}) {
  const api = useApi();
  const workspace = useWorkspace();

  const commentsQuery = useDocComments(api, workspace.id, doc.id);
  const revisionsQuery = useDocRevisions(api, workspace.id, doc.id);
  const updateComment = useUpdateDocCommentMutation(api, workspace.id);
  const deleteComment = useDeleteDocCommentMutation(api, workspace.id);
  const rollbackDoc = useRollbackDocMutation(api, workspace.id);

  const [replyTo, setReplyTo] = useState<string>();
  const [commentFilter, setCommentFilter] = useState<"open" | "resolved">("open");
  const [previewRevision, setPreviewRevision] = useState<DocRevision>();
  const [confirmRollbackRevision, setConfirmRollbackRevision] = useState<number>();

  const comments = commentsQuery.data?.comments ?? [];
  const openRoots = useMemo(
    () => comments.filter((c) => !c.parentId && c.resolvedAt === null),
    [comments],
  );
  const closedRoots = useMemo(
    () => comments.filter((c) => !c.parentId && c.resolvedAt !== null),
    [comments],
  );
  useEffect(() => {
    if (!threadId || !commentsQuery.isSuccess) return;
    const target = comments.find((c) => c.id === threadId);
    if (target) {
      setCommentFilter(target.resolvedAt !== null ? "resolved" : "open");
    }
  }, [comments, commentsQuery.isSuccess, threadId]);
  useEffect(() => {
    if (threadId && activeTab === "comments" && commentsQuery.isSuccess) {
      document.getElementById(`thread-${threadId}`)?.scrollIntoView?.({ block: "nearest" });
    }
  }, [activeTab, commentFilter, commentsQuery.isSuccess, threadId]);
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
      aria-label={t("docInspectorLabel")}
      className="flex min-w-0 flex-col gap-3 rounded-panel border border-divider/80 bg-surface p-3.5 shadow-(--shadow-card)"
    >
      {activeTab === "outline" && (
        <div
          className="min-h-0 flex-1 overflow-y-auto"
        >
          {outline.length > 0 ? (
            <ul className="grid gap-0.5">
              {outline.map((heading) => (
                <li key={`${heading.slug}-${heading.line}`}>
                  <button
                    type="button"
                    style={{ paddingLeft: `${(heading.level - 1) * 0.75 + 0.5}rem` }}
                    onClick={() => {
                      const target = document.getElementById(`doc-heading-${heading.slug}`);
                      target?.scrollIntoView?.({ behavior: "smooth", block: "start" });
                    }}
                    className="flex w-full cursor-pointer items-center gap-2 rounded-control py-1.5 pr-2 text-left text-caption text-ink/90 transition-colors hover:bg-surface-subtle hover:text-ink"
                  >
                    <span className="shrink-0 font-mono text-[10px] text-muted">H{heading.level}</span>
                    <span className="min-w-0 flex-1 truncate">{heading.text}</span>
                  </button>
                </li>
              ))}
            </ul>
          ) : (
            <p className="px-2 py-6 text-center text-caption text-muted">{t("docOutlineEmpty")}</p>
          )}
        </div>
      )}

      {activeTab === "comments" && (
        <div
          className="grid min-h-0 flex-1 content-start gap-2.5 overflow-y-auto"
        >
          <Button variant="ghost" size="sm" onClick={onComment}>{t("docAddCommentAction")}</Button>
          <div
            role="tablist"
            aria-label={t("docCommentsFilterLabel")}
            className="grid grid-cols-2 gap-1 rounded-control border border-divider/80 bg-surface-subtle p-0.5"
          >
            {(
              [
                ["open", "docThreadOpen", openRoots.length],
                ["resolved", "docCommentResolved", closedRoots.length],
              ] as const
            ).map(([filterKey, labelKey, count]) => {
              const selected = commentFilter === filterKey;
              return (
                <button
                  key={filterKey}
                  type="button"
                  role="tab"
                  aria-selected={selected}
                  onClick={() => setCommentFilter(filterKey)}
                  className={`inline-flex cursor-pointer items-center justify-center gap-1.5 rounded-[0.3125rem] px-2 py-1 text-caption font-medium transition-colors focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-action ${
                    selected
                      ? "bg-surface text-ink shadow-(--shadow-card)"
                      : "text-muted hover:text-ink"
                  }`}
                >
                  <span>{t(labelKey)}</span>
                  <span className="text-dense tabular-nums text-muted">{count}</span>
                </button>
              );
            })}
          </div>
          <LoadFeedback queries={[commentsQuery]} />
          {(updateComment.isError || deleteComment.isError) && (
            <Callout tone="warning" role="alert">
              {errorMessage(updateComment.error ?? deleteComment.error)}
            </Callout>
          )}
          {(() => {
            const visibleRoots = commentFilter === "open" ? openRoots : closedRoots;
            if (visibleRoots.length === 0) {
              if (!commentsQuery.isSuccess) return null;
              return (
                <p className="px-2 py-6 text-center text-caption text-muted">
                  {comments.length === 0
                    ? t("docCommentsEmpty")
                    : t(commentFilter === "open" ? "docCommentsOpenEmpty" : "docCommentsResolvedEmpty")}
                </p>
              );
            }
            return (
              <ul className="grid gap-2.5">
                {visibleRoots.map((root) => {
                  const threadComments = [root, ...comments.filter((c) => c.parentId === root.id)];
                  return (
                    <li key={root.id} id={`thread-${root.id}`} className="grid gap-1.5">
                      <ul className="grid gap-1">
                        {threadComments.map((comment) => {
                          const detached = !attached?.has(comment.id);
                          const resolved = comment.resolvedAt !== null;
                          const author = actorLabel(
                            { type: comment.authorType, id: comment.authorId },
                            members,
                            membersTruncated,
                            agents,
                          );
                          return (
                            <li
                              key={comment.id}
                              className={`grid gap-2 rounded-control border p-2.5 text-caption ${
                                resolved
                                  ? "border-divider/60 bg-surface-subtle/30 opacity-85"
                                  : "border-divider bg-surface-subtle/45"
                              }`}
                            >
                              <div className="flex flex-wrap items-center justify-between gap-1.5">
                                <span className="font-medium text-ink">{author}</span>
                                <div className="flex flex-wrap items-center gap-1">
                                  {resolved && <Badge tone="success">{t("docCommentResolved")}</Badge>}
                                  <span className="text-dense text-muted">
                                    {formatDateTimeShort(comment.createdAt)}
                                  </span>
                                </div>
                              </div>

                              {comment.anchorQuote && (
                                <div className="grid gap-1 rounded-control border-s-2 border-action bg-surface px-2.5 py-1.5">
                                  <div className="flex flex-wrap items-center justify-between gap-1.5">
                                    <blockquote className="min-w-0 flex-1 text-dense italic text-muted wrap-anywhere">
                                      {comment.anchorQuote}
                                    </blockquote>
                                    {detached ? (
                                      <Badge tone="warning">{t("docCommentDetached")}</Badge>
                                    ) : (
                                      <Button
                                        size="sm"
                                        variant="ghost"
                                        onClick={() =>
                                          document
                                            .querySelector(`[data-thread="${CSS.escape(comment.id)}"]`)
                                            ?.scrollIntoView({ block: "center" })
                                        }
                                      >
                                        {t("docJumpToPassage")}
                                      </Button>
                                    )}
                                  </div>
                                </div>
                              )}

                              <Markdown
                                source={
                                  comment.reply_notice === "failed"
                                    ? t("docReplyFailed")
                                    : comment.reply_notice === "empty"
                                      ? t("docReplyEmpty")
                                      : comment.body
                                }
                                slug={slug}
                                members={members}
                                agents={agents}
                              />

                              {comment.chatId && comment.runId && (
                                <div>
                                  <NavigationLink
                                    href={paths.chat(slug, comment.chatId, { runId: comment.runId })}
                                    className="inline-flex items-center gap-1 rounded-control bg-info-surface px-2 py-1 text-dense font-medium text-info-ink no-underline! hover:underline!"
                                  >
                                    {t("docCommentRunReceipt")}
                                  </NavigationLink>
                                </div>
                              )}

                              <div className="flex flex-wrap items-center gap-1.5 pt-0.5">
                                <Button size="sm" variant="ghost" onClick={() => setReplyTo(comment.id)}>
                                  {t("docCommentReply")}
                                </Button>
                                {comment.id === root.id && (
                                  <Button
                                    variant="secondary"
                                    size="sm"
                                    disabled={updateComment.isPending}
                                    onClick={() => {
                                      updateComment.reset();
                                      updateComment.mutate({
                                        docId: doc.id,
                                        commentId: comment.id,
                                        input: { resolved: !resolved },
                                      });
                                    }}
                                  >
                                    {t(resolved ? "docCommentReopenAction" : "docCommentResolveAction")}
                                  </Button>
                                )}
                                <Button
                                  variant="ghost"
                                  size="sm"
                                  className="text-danger-ink! hover:bg-danger-surface!"
                                  disabled={deleteComment.isPending}
                                  onClick={() => {
                                    deleteComment.reset();
                                    deleteComment.mutate({ docId: doc.id, commentId: comment.id });
                                  }}
                                >
                                  {t("docCommentDeleteAction")}
                                </Button>
                              </div>
                              {replyTo === comment.id && (
                                <DocCommentComposer
                                  doc={doc}
                                  members={members}
                                  parentId={comment.id}
                                  onSubmitted={() => setReplyTo(undefined)}
                                  onClose={() => setReplyTo(undefined)}
                                />
                              )}
                            </li>
                          );
                        })}
                      </ul>
                      <DocThreadRunStatus threadComments={threadComments} slug={slug} agents={agents} />
                    </li>
                  );
                })}
              </ul>
            );
          })()}
        </div>
      )}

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
