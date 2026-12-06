"use client";

import {
  paths, useDeleteDocCommentMutation, useDocComments, useDocDiscussionRuns, useUpdateDocCommentMutation,
  type Agent, type DocComment, type Member,
} from "@baton/core";
import { Avatar, Badge, Button, Callout, ConfirmDialog } from "@baton/ui";
import { useEffect, useId, useRef, useState } from "react";
import { formatDateTimeShort, t } from "../i18n";
import { actorLabel } from "../issues/issue-display";
import { useApi } from "../platform/api-context";
import { useAuth } from "../platform/auth-context";
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";
import { LoadFeedback } from "../shared/load-feedback";
import { Markdown } from "../shared/markdown";
import type { SelectionAnchor } from "./body-decorations";
import { DocCommentComposer } from "./doc-comment-composer";
import { DocThreadRunStatus } from "./doc-thread-run-status";

const FOLD_REPLY_THRESHOLD = 3;
const VISIBLE_TAIL_REPLIES = 2;

export default function DocDiscussionPanel({ docId, slug, members, membersTruncated, agents, attached, draft, thread, onSelectThread, onStartDraft, onEndDraft }: {
  docId: string;
  slug: string;
  members: readonly Member[];
  membersTruncated?: boolean;
  agents?: readonly Agent[];
  attached?: ReadonlySet<string>;
  draft?: SelectionAnchor;
  thread?: { id: string };
  onSelectThread?: (id: string | undefined) => void;
  onStartDraft: () => void;
  onEndDraft: (threadId?: string) => void;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const { me } = useAuth();
  const commentsQuery = useDocComments(api, workspace.id, docId);
  const runsQuery = useDocDiscussionRuns(api, workspace.id, docId);
  const updateComment = useUpdateDocCommentMutation(api, workspace.id);
  const deleteComment = useDeleteDocCommentMutation(api, workspace.id);
  const tabsId = useId();
  const [filter, setFilter] = useState<"open" | "resolved">("open");
  const [deleting, setDeleting] = useState<DocComment>();
  const [replyTo, setReplyTo] = useState<string>();
  const [unavailable, setUnavailable] = useState(false);
  const [expandedThreads, setExpandedThreads] = useState<ReadonlySet<string>>(() => new Set());
  const skipPanelScrollRef = useRef<string | undefined>(undefined);

  function expandThread(rootId: string) {
    setExpandedThreads(prev => {
      if (prev.has(rootId)) return prev;
      const next = new Set(prev);
      next.add(rootId);
      return next;
    });
  }

  function selectFromPanel(id: string) {
    skipPanelScrollRef.current = id;
    onSelectThread?.(id);
  }

  const comments = commentsQuery.data?.comments ?? [];
  const openRoots = comments.filter(c => !c.parentId && !c.resolvedAt);
  const resolvedRoots = comments.filter(c => !c.parentId && c.resolvedAt);
  const target = thread && comments.find(c => c.id === thread.id);
  const targetRoot = target?.parentId ? comments.find(c => c.id === target.parentId) : target;
  const targetId = targetRoot?.id;
  const targetFilter = targetRoot?.resolvedAt ? "resolved" : "open";
  useEffect(() => {
    if (targetId) {
      setFilter(targetFilter);
      expandThread(targetId);
    }
  }, [thread, targetId, targetFilter]);
  useEffect(() => {
    if (!targetId || filter !== targetFilter) return;
    if (skipPanelScrollRef.current === targetId) {
      skipPanelScrollRef.current = undefined;
      return;
    }
    const scrollEl = (target?.parentId ? document.getElementById(`comment-${target.id}`) : null)
      ?? document.getElementById(`thread-${targetId}`);
    scrollEl?.scrollIntoView?.({ block: "nearest" });
  }, [thread, filter, target, targetId, targetFilter]);
  useEffect(() => {
    if (draft) {
      setFilter("open");
      setReplyTo(undefined);
      setUnavailable(false);
    }
  }, [draft]);

  const roots = filter === "open" ? openRoots : resolvedRoots;
  const tabs = [
    { key: "open", label: "docThreadOpen", count: openRoots.length },
    { key: "resolved", label: "docCommentResolved", count: resolvedRoots.length },
  ] as const;
  const error = updateComment.error;
  const deletedReplies = deleting && !deleting.parentId ? comments.filter(comment => comment.parentId === deleting.id).length : 0;
  const cancelledRuns = deleting && !deleting.parentId ? runsQuery.data?.runs.filter(run => run.threadId === deleting.id).length ?? 0 : 0;
  function saved(comment: DocComment) {
    setUnavailable(Boolean(comment.unavailable_agents?.length));
  }

  return <div className="grid min-w-0 content-start gap-3">
    <div className="flex flex-wrap items-center justify-between gap-2">
      <h2 className="text-control font-semibold text-ink">{t("docTabComments")}</h2>
      <Button variant="ghost" size="sm" onClick={onStartDraft}>{t("docAddCommentAction")}</Button>
    </div>
    <div role="tablist" aria-label={t("docCommentsFilterLabel")} className="grid grid-cols-2 rounded-control border border-divider bg-surface-subtle p-0.5">
      {tabs.map(({ key, label, count }) => <button key={key} id={tabsId + key} type="button" role="tab"
        aria-selected={filter === key} aria-controls={tabsId + "-panel"} tabIndex={filter === key ? 0 : -1}
        onClick={() => setFilter(key)}
        onKeyDown={event => {
          const next = event.key === "Home" ? "open" : event.key === "End" ? "resolved"
            : event.key === "ArrowLeft" || event.key === "ArrowRight" ? (key === "open" ? "resolved" : "open") : undefined;
          if (!next) return;
          event.preventDefault();
          setFilter(next);
          document.getElementById(tabsId + next)?.focus();
        }}
        className={`flex cursor-pointer items-center justify-center gap-1.5 rounded-control px-2 py-1.5 text-caption font-medium focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-action ${filter === key ? "bg-surface text-ink" : "text-muted hover:text-ink"}`}>
        {t(label)} <span className="tabular-nums text-muted">{count}</span>
      </button>)}
    </div>
    {unavailable && <Callout tone="warning" role="status">{t("docCommentAgentUnavailable")}</Callout>}
    <LoadFeedback queries={[commentsQuery]} />
    {error && <Callout tone="warning" role="alert">{errorMessage(error)}</Callout>}
    {draft && <section role="group" aria-label={t("docCommentPopoverTitle")}
        className="grid min-w-0 gap-2 rounded-control border border-divider p-2.5">
        {draft.anchorQuote && <blockquote className="max-h-28 overflow-auto border-s border-action ps-2 text-caption text-muted whitespace-pre-wrap wrap-anywhere">
          {draft.anchorQuote}
        </blockquote>}
        <DocCommentComposer docId={docId} members={members} anchor={draft}
          onClose={() => onEndDraft()} onSubmitted={comment => { onEndDraft(comment.id); saved(comment); }} />
    </section>}
    <div id={tabsId + "-panel"} role="tabpanel" aria-labelledby={tabsId + filter} className="grid min-w-0 gap-3">
      {roots.length === 0 && commentsQuery.isSuccess && !(draft && filter === "open") && <p className="py-4 text-caption text-muted">
        {t(filter === "resolved" ? "docCommentsResolvedEmpty" : comments.length === 0 ? "docCommentsEmpty" : "docCommentsOpenEmpty")}
      </p>}
      {roots.length > 0 && <ul className="grid min-w-0 gap-3">
        {roots.map(root => {
          const replies = comments.filter(c => c.parentId === root.id);
          const threadComments = [root, ...replies];
          const runs = runsQuery.isError ? [] : runsQuery.data?.runs.filter(row => row.threadId === root.id) ?? [];
          const shownRuns = new Set(runs.map(({ run }) => run.id));
          const answered = new Set(threadComments.filter(c => c.authorType === "agent").map(c => c.runId));
          const isActive = targetId === root.id;
          const isExpanded = expandedThreads.has(root.id) || isActive;
          const shouldFold = !isExpanded && replies.length > FOLD_REPLY_THRESHOLD;
          const hiddenCount = shouldFold ? replies.length - VISIBLE_TAIL_REPLIES : 0;
          const visibleReplies = shouldFold ? replies.slice(-VISIBLE_TAIL_REPLIES) : replies;
          const resolverLabel = root.resolvedAt && root.resolvedBy
            ? actorLabel(
                {
                  type: agents?.some(a => a.id === root.resolvedBy) ? "agent" : "member",
                  id: root.resolvedBy,
                },
                members,
                membersTruncated,
                agents,
              )
            : undefined;
          const renderComment = (comment: DocComment) => {
            const canManage = workspace.role === "owner" || workspace.role === "admin" ||
              (comment.authorType === "member" && comment.authorId === me.user.id);
            const author = actorLabel({ type: comment.authorType, id: comment.authorId }, members, membersTruncated, agents);
            const avatar = comment.authorType === "agent"
              ? agents?.find(a => a.id === comment.authorId)?.avatar
              : members.find(m => m.userId === comment.authorId)?.avatar;
            const body = comment.reply_notice === "failed" ? t("docReplyFailed") :
              comment.reply_notice === "empty" ? t("docReplyEmpty") : comment.body;
            const isHighlightedReply = Boolean(target?.parentId && target.id === comment.id);
            return <li
              key={comment.id}
              id={`comment-${comment.id}`}
              data-highlighted={isHighlightedReply ? "true" : undefined}
              className={`grid min-w-0 gap-1.5 border-t border-divider py-2 text-caption ${isHighlightedReply ? "rounded-control bg-info-surface/30 px-1.5" : ""}`}
            >
              <div className="flex min-w-0 flex-wrap items-center justify-between gap-x-2 gap-y-1">
                <span className="flex min-w-0 items-center gap-1.5">
                  <span aria-hidden="true" className="inline-flex shrink-0">
                    <Avatar
                      kind={comment.authorType === "agent" ? "agent" : "member"}
                      seed={comment.authorId}
                      name={author}
                      avatar={avatar}
                      size="xs"
                    />
                  </span>
                  <span className="min-w-0 font-medium text-ink wrap-anywhere">{author}</span>
                </span>
                <time dateTime={comment.createdAt} className="shrink-0 text-dense text-muted">{formatDateTimeShort(comment.createdAt)}</time>
              </div>
              <Markdown source={body} slug={slug} members={members} agents={agents} />
              {comment.chatId && comment.runId && !shownRuns.has(comment.runId) &&
                (comment.authorType === "agent" || !answered.has(comment.runId)) && <NavigationLink
                  href={paths.chat(slug, comment.chatId, { runId: comment.runId })} className="justify-self-start text-info-ink"
                >{t("docCommentRunReceipt")}</NavigationLink>}
              <div className="flex flex-wrap gap-1">
                <Button size="sm" variant="ghost" onClick={(event) => {
                  event.stopPropagation();
                  selectFromPanel(root.id);
                  setReplyTo(comment.id);
                  setUnavailable(false);
                }}>{t("docCommentReply")}</Button>
                {canManage && comment.id === root.id && <Button variant="ghost" size="sm" disabled={updateComment.isPending} onClick={(event) => {
                  event.stopPropagation();
                  const reopening = Boolean(root.resolvedAt);
                  void updateComment
                    .mutateAsync({ docId, commentId: root.id, input: { resolved: !reopening } })
                    .then(() => {
                      if (reopening) {
                        setFilter("open");
                        onSelectThread?.(root.id);
                      } else if (targetId === root.id) {
                        onSelectThread?.(undefined);
                      }
                    })
                    .catch(() => undefined);
                }}>{t(root.resolvedAt ? "docCommentReopenAction" : "docCommentResolveAction")}</Button>}
                {canManage && <Button variant="ghost" size="sm" disabled={deleteComment.isPending}
                  className="text-danger-ink! hover:bg-danger-surface!" onClick={(event) => {
                    event.stopPropagation();
                    deleteComment.reset();
                    setDeleting(comment);
                  }}
                >{t("docCommentDeleteAction")}</Button>}
              </div>
            </li>;
          };
          return <li
            key={root.id}
            id={`thread-${root.id}`}
            data-active={isActive ? "true" : undefined}
            onClick={() => selectFromPanel(root.id)}
            className={`grid min-w-0 gap-2 rounded-panel border p-2.5 transition-colors ${
              isActive ? "border-action bg-info-surface/20" : "border-divider"
            }`}
          >
            {root.anchorQuote && <div className="grid min-w-0 gap-1">
              <blockquote className="max-h-28 overflow-auto border-s border-action ps-2 text-caption text-muted whitespace-pre-wrap wrap-anywhere">
                {root.anchorQuote}
              </blockquote>
              <div className="justify-self-start">
                {attached?.has(root.id) ? <Button size="sm" variant="ghost" onClick={(event) => {
                  event.stopPropagation();
                  selectFromPanel(root.id);
                  const scrollTarget = () =>
                    document.querySelector(`[data-thread="${CSS.escape(root.id)}"]`)?.scrollIntoView?.({ block: "center" });
                  if (document.querySelector(`[data-thread="${CSS.escape(root.id)}"]`)) {
                    scrollTarget();
                  } else {
                    requestAnimationFrame(scrollTarget);
                  }
                }}>{t("docJumpToPassage")}</Button> : <Badge tone="warning">{t("docCommentDetached")}</Badge>}
              </div>
            </div>}
            {root.resolvedAt && (
              <p className="text-dense text-muted">
                {resolverLabel
                  ? t("docCommentResolvedBy", { actor: resolverLabel, time: formatDateTimeShort(root.resolvedAt) })
                  : `${t("docCommentResolved")} · ${formatDateTimeShort(root.resolvedAt)}`}
              </p>
            )}
            <ul className="grid min-w-0">
              {renderComment(root)}
              {hiddenCount > 0 && (
                <li className="border-t border-divider py-1.5">
                  <Button
                    size="sm"
                    variant="ghost"
                    onClick={(event) => {
                      event.stopPropagation();
                      expandThread(root.id);
                    }}
                  >
                    {t("docCommentShowEarlierReplies", { count: hiddenCount })}
                  </Button>
                </li>
              )}
              {visibleReplies.map(renderComment)}
            </ul>
            {runs.map(({ run }) => <DocThreadRunStatus key={run.id} run={run} slug={slug} agents={agents}
              onStopped={() => void runsQuery.refetch()} />)}
            {replyTo && threadComments.some(c => c.id === replyTo) && <DocCommentComposer key={replyTo}
              docId={docId} members={members} parentId={replyTo}
              onClose={() => setReplyTo(undefined)} onSubmitted={comment => {
                setReplyTo(current => current === replyTo ? undefined : current);
                saved(comment);
              }}
            />}
          </li>;
        })}
      </ul>}
      {deleting && <ConfirmDialog title={t("docCommentDeleteAction")} cancelLabel={t("cancel")}
        pending={deleteComment.isPending} error={deleteComment.isError ? errorMessage(deleteComment.error) : undefined}
        onClose={() => setDeleting(undefined)}
        onConfirm={() => {
          void deleteComment.mutateAsync({ docId, commentId: deleting.id }).then(() => {
            if (targetId === deleting.id) onSelectThread?.(undefined);
            setDeleting(undefined);
          }).catch(() => undefined);
        }}>
        <p className="line-clamp-3 whitespace-pre-wrap wrap-anywhere">{deleting.body}</p>
        {(deletedReplies > 0 || cancelledRuns > 0) && <p>{t("docDeleteThreadReplies", { count: deletedReplies })}</p>}
        {cancelledRuns > 0 && <p>{t("docDeleteThreadRuns", { count: cancelledRuns })}</p>}
      </ConfirmDialog>}
    </div>
  </div>;
}
