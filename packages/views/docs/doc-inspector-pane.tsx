"use client";

import {
  extractDocOutline,
  isCommentAnchorDetached,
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
import { Badge, Button, Callout } from "@baton/ui";
import { useEffect, useId, useMemo, useState } from "react";
import { formatDateTimeShort, t } from "../i18n";
import { actorLabel } from "../issues/issue-display";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";
import { LoadFeedback } from "../shared/load-feedback";
import { Markdown } from "../shared/markdown";
import { DocCommentComposer } from "./doc-comment-composer";
import { DocRevisionPreviewDialog } from "./doc-dialogs";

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
  activeContent,
  slug,
  members,
  membersTruncated,
  agents,
  activeTab, threadId,
  onChangeTab,
  onAdoptedDoc,
}: {
  doc: DocDetail;
  activeContent: string;
  slug: string;
  members: readonly Member[];
  membersTruncated?: boolean;
  agents?: readonly Agent[];
  activeTab: DocInspectorTab;
  threadId?: string | null;
  onChangeTab: (tab: DocInspectorTab) => void;
  onAdoptedDoc?: (updated: DocDetail) => void;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const tabsetId = useId();

  const commentsQuery = useDocComments(api, workspace.id, doc.id);
  const revisionsQuery = useDocRevisions(api, workspace.id, doc.id);
  const updateComment = useUpdateDocCommentMutation(api, workspace.id);
  const deleteComment = useDeleteDocCommentMutation(api, workspace.id);
  const rollbackDoc = useRollbackDocMutation(api, workspace.id);

  const [replyTo, setReplyTo] = useState<string>();
  const [previewRevision, setPreviewRevision] = useState<DocRevision>();

  const outline = useMemo(() => extractDocOutline(activeContent), [activeContent]);
  const comments = commentsQuery.data?.comments ?? [];
  useEffect(() => {
    if (threadId && activeTab === "comments" && commentsQuery.isSuccess) {
      document.getElementById(`thread-${threadId}`)?.scrollIntoView?.({ block: "nearest" });
    }
  }, [activeTab, commentsQuery.isSuccess, threadId]);
  const revisions = useMemo(
    () => [...(revisionsQuery.data?.revisions ?? [])].sort((a, b) => b.revision - a.revision),
    [revisionsQuery.data?.revisions],
  );

  function handleRollback(targetRevision: number) {
    rollbackDoc.reset();
    rollbackDoc.mutate(
      {
        id: doc.id,
        input: { targetRevision, expectedRevision: doc.revision },
      },
      {
        onSuccess: (rolledBack) => {
          setPreviewRevision(undefined);
          onAdoptedDoc?.(rolledBack);
        },
      },
    );
  }

  const tabs: readonly { key: DocInspectorTab; label: string; count?: number }[] = [
    { key: "outline", label: t("docTabOutline"), count: outline.length || undefined },
    { key: "comments", label: t("docTabComments"), count: comments.length || undefined },
    { key: "history", label: t("docTabHistory"), count: revisions.length || undefined },
  ];

  return (
    <aside
      aria-label={t("docInspectorLabel")}
      className="flex min-w-0 flex-col gap-3 rounded-panel border border-divider/80 bg-surface p-3.5 shadow-(--shadow-card)"
    >
      <div
        role="tablist"
        aria-label={t("docInspectorLabel")}
        className="grid grid-cols-3 gap-1 rounded-control bg-surface-subtle p-1"
      >
        {tabs.map((tab) => {
          const selected = activeTab === tab.key;
          return (
            <button
              key={tab.key}
              id={`${tabsetId}-tab-${tab.key}`}
              type="button"
              role="tab"
              aria-selected={selected}
              aria-controls={`${tabsetId}-panel-${tab.key}`}
              onClick={() => onChangeTab(tab.key)}
              className={`inline-flex min-h-7 cursor-pointer items-center justify-center gap-1 rounded-control px-2 py-1 text-caption font-medium transition-colors ${
                selected ? "bg-surface text-ink shadow-[0_1px_2px_rgb(24_24_27/0.06)]" : "text-muted hover:text-ink"
              }`}
            >
              <span className="truncate">{tab.label}</span>
              {tab.count !== undefined && (
                <span className="rounded-full bg-surface-subtle px-1.5 py-0.2 font-mono text-[10.5px] tabular-nums text-muted">
                  {tab.count}
                </span>
              )}
            </button>
          );
        })}
      </div>

      {activeTab === "outline" && (
        <div
          id={`${tabsetId}-panel-outline`}
          role="tabpanel"
          aria-labelledby={`${tabsetId}-tab-outline`}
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
          id={`${tabsetId}-panel-comments`}
          role="tabpanel"
          aria-labelledby={`${tabsetId}-tab-comments`}
          className="grid min-h-0 flex-1 content-start gap-2.5 overflow-y-auto"
        >
          <LoadFeedback queries={[commentsQuery]} />
          {(updateComment.isError || deleteComment.isError) && (
            <Callout tone="warning" role="alert">
              {errorMessage(updateComment.error ?? deleteComment.error)}
            </Callout>
          )}
          {comments.length > 0 ? (
            <ul className="grid gap-2.5">
              {[false, true].map(closed => {
                const roots = comments.filter(c => !c.parentId && Boolean(c.resolvedAt) === closed);
                if (!roots.length) return null;
                return <li key={String(closed)}><h3 className="mb-2 font-medium">{t(closed ? "docThreadClosed" : "docThreadOpen")}</h3>
                <ul className="grid gap-2">{roots.map(root => <li key={root.id} id={`thread-${root.id}`}>
                <ul className="grid gap-1">{[root, ...comments.filter(c => c.parentId === root.id)].map((comment) => {
                const detached = isCommentAnchorDetached(doc.content, comment.anchorQuote);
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
                      resolved ? "border-divider/60 bg-surface-subtle/30 opacity-85" : "border-divider bg-surface-subtle/45"
                    }`}
                  >
                    <div className="flex flex-wrap items-center justify-between gap-1.5">
                      <span className="font-medium text-ink">{author}</span>
                      <div className="flex flex-wrap items-center gap-1">
                        {resolved && <Badge tone="success">{t("docCommentResolved")}</Badge>}
                        <span className="text-dense text-muted">{formatDateTimeShort(comment.createdAt)}</span>
                      </div>
                    </div>

                    {comment.anchorQuote && (
                      <div className="grid gap-1 rounded-control border-s-2 border-action bg-surface px-2.5 py-1.5">
                        <div className="flex flex-wrap items-center justify-between gap-1.5">
                          <blockquote className="min-w-0 flex-1 text-dense italic text-muted wrap-anywhere">
                            {comment.anchorQuote}
                          </blockquote>
                          {detached && <Badge tone="warning">{t("docCommentDetached")}</Badge>}
                        </div>
                      </div>
                    )}

                    <Markdown source={comment.reply_notice === "failed" ? t("docReplyFailed") : comment.reply_notice === "empty" ? t("docReplyEmpty") : comment.body} slug={slug} members={members} agents={agents} />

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
                      <Button size="sm" variant="ghost" onClick={() => setReplyTo(comment.id)}>{t("docCommentReply")}</Button>
                      {comment.id === root.id && <Button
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
                      </Button>}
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
                    {replyTo === comment.id && <DocCommentComposer doc={doc} members={members} parentId={comment.id}
                      onSubmitted={() => setReplyTo(undefined)} onClose={() => setReplyTo(undefined)} />}
                  </li>
                );
              })}</ul></li>)}</ul></li>;
              })}
            </ul>
          ) : (
            commentsQuery.isSuccess && (
              <p className="px-2 py-6 text-center text-caption text-muted">{t("docCommentsEmpty")}</p>
            )
          )}
        </div>
      )}

      {activeTab === "history" && (
        <div
          id={`${tabsetId}-panel-history`}
          role="tabpanel"
          aria-labelledby={`${tabsetId}-tab-history`}
          className="grid min-h-0 flex-1 content-start gap-2.5 overflow-y-auto"
        >
          <LoadFeedback queries={[revisionsQuery]} />
          {rollbackDoc.isError && !previewRevision && (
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
                    <p className="text-ink wrap-anywhere">{rev.summary || t("docHistoryNoSummary")}</p>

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
                      {!isCurrent && (
                        <Button
                          variant="ghost"
                          size="sm"
                          loading={rollbackDoc.isPending && rollbackDoc.variables?.input.targetRevision === rev.revision}
                          disabled={rollbackDoc.isPending}
                          onClick={() => handleRollback(rev.revision)}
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
          currentDoc={doc}
          pendingRollback={rollbackDoc.isPending}
          rollbackError={rollbackDoc.isError ? errorMessage(rollbackDoc.error) : undefined}
          onRollback={handleRollback}
          onClose={() => setPreviewRevision(undefined)}
        />
      )}
    </aside>
  );
}
