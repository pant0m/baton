import {
  activeIssueRunsQueryOptions, adoptCommentRevision, COMMENT_PIN_LIMIT, generateClientOpId, parseBusyRunConflict, paths, QUICK_REACTION_EMOJIS,
  useCreateCommentMutation, useDeleteCommentMutation, usePinCommentMutation, useResolveCommentMutation, useToggleCommentReactionMutation,
  useUpdateCommentMutation,
  type Actor, type Agent, type BusyRunConflict, type Comment, type CreateCommentInput, type CreateCommentResponse, type Member,
} from "@baton/core";
import { Avatar, Badge, Button, Callout, CloseIcon, ConfirmDialog, Menu, MoreHorizontalIcon, PinIcon, useCopy, type MenuItem } from "@baton/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState, type ReactNode } from "react";
import { describeError, errorMessage } from "../shared/error-message";
import { t } from "../i18n";
import { useAuth } from "../platform/auth-context";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { runWaitLabel } from "../runs/run-display";
import { useCommentDraft } from "../shared/issue-view-provider";
import { AttachmentLinks } from "./attachment-list";
import { BusyRunDialog } from "./busy-run-dialog";
import {
  CommentAnnotationTray,
  CommentAnnotationTrayProvider,
  CommentSelectionBubble,
  useAnnotationTrayState,
  useOptionalAnnotationTray,
} from "./comment-annotations";
import { CommentEditor } from "./comment-editor";
import { CommentSteering } from "./comment-steering";
import { useRevisionSave } from "./conflict-dialog";
import { actorLabel, IssueTime } from "./issue-display";
import { Markdown } from "../shared/markdown";
import { findById, findMember } from "../shared/actor-directory";
import { agentName } from "../shared/actor-options";

export type CommentContext = {
  issueId: string;
  issueIdentifier?: string;
  assignee?: Actor | null;
  agents?: readonly Agent[];
  members: readonly Member[];
  membersReady: boolean;
  membersTruncated?: boolean;
  apiBase: string;
  highlightedCommentId?: string | null;
  /** Pinned comments on the issue; the pin action is offered only when it is known. */
  pinnedCount?: number;
  onCreateSubtaskFromComment?: (comment: Comment) => void;
};
type Context = CommentContext;
type ThreadProps = Context & { root?: Comment; replies: readonly Comment[]; afterComment?: (comment: Comment) => ReactNode; footer?: ReactNode };
type Receipt = Pick<CreateCommentResponse, "triggeredRuns" | "runInputs">;

export function NewComment({ issueId, assignee, agents, members, membersReady, membersTruncated, replyToId, close, compact, inline }: Context & {
  replyToId?: string; close?: () => void; compact?: boolean; inline?: boolean;
}) {
  const api = useApi();
  const { id, slug } = useWorkspace();
  const send = useCreateCommentMutation(api, id);
  const { readDraft, saveDraft, clearDraft } = useCommentDraft(issueId, replyToId);
  const [generation, setGeneration] = useState(0);
  const [initialBody, setInitialBody] = useState(() => readDraft());
  const [receipt, setReceipt] = useState<Receipt>();
  const triggeredRuns = receipt?.triggeredRuns.filter(run =>
    !receipt.runInputs.some(input => input.runId === run.id && input.kind === "steer_comment")) ?? [];
  const queuedRuns = useQuery({
    ...activeIssueRunsQueryOptions(api, id, issueId, "queued"),
    enabled: triggeredRuns.some(run => run.status === "queued" && !run.waitReason),
  });

  const attempt = useRef<CreateCommentInput | null>(null);
  const [busy, setBusy] = useState<{ conflict: BusyRunConflict; input: CreateCommentInput; revision: number }>();
  const error = send.isError && !parseBusyRunConflict(send.error) ? errorMessage(send.error) : undefined;

  async function submit(input: CreateCommentInput) {
    try {
      const { triggeredRuns, runInputs } = await send.mutateAsync({ issueId, input });
      attempt.current = null;
      setBusy(undefined);
      clearDraft();
      setInitialBody("");
      if (triggeredRuns.length || runInputs.length) setReceipt({ triggeredRuns, runInputs });
      else {
        setReceipt(undefined);
        close?.();
      }
      setGeneration(value => value + 1);
    } catch (cause) {
      const conflict = parseBusyRunConflict(cause);
      if (conflict) setBusy(previous => ({ conflict, input, revision: (previous?.revision ?? 0) + 1 }));
    }
  }

  return <>
    {(!replyToId || !close || !receipt) && <CommentEditor key={generation} initial={initialBody} issueId={issueId} replyToId={replyToId} members={members} membersReady={membersReady} membersTruncated={membersTruncated}
      label={t(replyToId ? "issueReplyBody" : "issueCommentBody")} comment="create" compact={compact}
      submitLabel={t(inline ? "issueSendReply" : "issueSend")} autoFocus={!!replyToId && !inline} assignee={assignee} recipientAgents={agents}
      pending={send.isPending} error={busy ? undefined : error} onCancel={close}
      onMarkdownChange={saveDraft}
      onDraftChange={() => { attempt.current = null; }}
      onSubmit={(body, attachmentIds, isNote) => {
        const nextInput = attempt.current ?? {
          body, replyToId, attachmentIds, ...(isNote && { isNote }), client_op_id: generateClientOpId(),
        };
        attempt.current = nextInput;
        return submit(nextInput);
      }} />}
    {receipt && <Callout tone="info" role="status">
      <div className="flex items-start justify-between gap-2">
        <ul className="grid min-w-0 gap-1">
          {triggeredRuns.map(run => {
            const queued = queuedRuns.data?.find(item => item.id === run.id);
            const wait = runWaitLabel(run.waitReason ?? queued?.waitReason, run.waitIssueIdentifier ?? queued?.waitIssueIdentifier);
            return <li key={run.id} className="flex flex-wrap items-baseline gap-x-2 gap-y-0.5 wrap-anywhere">
              <span className="font-medium">{t("commentReceiptTriggered")} · {agentName(run.agentId, agents)}</span>
              {wait && <span>{wait}</span>}
              <NavigationLink href={paths.run(slug, run.id)}>{t("commentReceiptOpenRun")}</NavigationLink>
            </li>;
          })}
          {receipt.runInputs.filter(input => input.kind === "steer_comment" || !receipt.triggeredRuns.some(run => run.id === input.runId))
            .map(input => <li key={input.id} className="flex flex-wrap items-baseline gap-x-2 gap-y-0.5">
              <span className="font-medium">{input.kind === "steer_comment"
                ? t("commentReceiptSteered") : t("commentReceiptQueuedInput")}</span>
              <NavigationLink href={paths.run(slug, input.runId)}>{t("commentReceiptOpenSteeredRun")}</NavigationLink>
            </li>)}
        </ul>
        <Button variant="ghost" size="sm" aria-label={t("commentReceiptDismiss")} onClick={() => {
          setReceipt(undefined);
          if (replyToId) close?.();
        }}><CloseIcon /></Button>
      </div>
    </Callout>}
    {busy && <BusyRunDialog key={busy.revision} conflict={busy.conflict} hasAttachments={!!busy.input.attachmentIds?.length}
      pending={send.isPending} error={error} onClose={() => {
        setBusy(undefined);
        send.reset();
      }} onConfirm={busyActions => { void submit({ ...busy.input, busy_actions: busyActions }); }} />}
  </>;
}

function EditComment({ comment, issueId, members, membersReady, membersTruncated, close }: Context & { comment: Comment; close: () => void }) {
  const api = useApi();
  const { id } = useWorkspace();
  const cache = useQueryClient();
  const save = useUpdateCommentMutation(api, id);
  const [initial] = useState(comment);
  const revisionSave = useRevisionSave("body", current => {
    if ("body" in current) {
      adoptCommentRevision(cache, id, issueId, initial.id, current);
    }
    close();
  });
  return <>
    <CommentEditor initial={initial.body} autoFocus issueId={issueId} members={members} membersReady={membersReady} membersTruncated={membersTruncated} allowUploads={false}
      label={t("issueEditCommentBody")} comment="edit" submitLabel={t("save")} onCancel={close}
      pending={revisionSave.pending} error={revisionSave.error}
      onSubmit={body => revisionSave.submit(body, initial.revision, async revision => {
        await save.mutateAsync({ id: initial.id, input: { body, revision } });
        close();
      })} />
    {revisionSave.dialog}
  </>;
}

function nodeInsideElement(container: HTMLElement, node: Node | null): boolean {
  if (!node) return false;
  const el = node.nodeType === Node.ELEMENT_NODE ? (node as Element) : node.parentElement;
  return Boolean(el && container.contains(el));
}

function CommentReactionsBar({ issueId, comment }: { issueId: string; comment: Comment }) {
  const api = useApi();
  const { id: wsId } = useWorkspace();
  const toggleReaction = useToggleCommentReactionMutation(api, wsId);
  const [pickerOpen, setPickerOpen] = useState(false);
  const activeReactions = comment.reactions.filter(item => item.count > 0);

  function handleToggle(emoji: string) {
    if (typeof (api as { toggleCommentReaction?: unknown }).toggleCommentReaction !== "function") return;
    toggleReaction.mutate({ issueId, commentId: comment.id, emoji });
  }

  return (
    <div className="flex flex-wrap items-center gap-1.5" data-comment-reactions={comment.id}>
      {activeReactions.map(reaction => (
        <button
          key={reaction.emoji}
          type="button"
          aria-pressed={reaction.reactedByMe}
          aria-label={t("commentReactionToggle", { emoji: reaction.emoji })}
          disabled={toggleReaction.isPending}
          onClick={() => handleToggle(reaction.emoji)}
          className={`inline-flex cursor-pointer items-center gap-1 rounded-full border px-2 py-0.5 text-caption tabular-nums transition-colors ${
            reaction.reactedByMe
              ? "border-action/45 bg-info-surface font-medium text-info-ink"
              : "border-divider bg-surface-subtle/60 text-muted hover:border-border-strong hover:text-ink"
          }`}
        >
          <span>{reaction.emoji}</span>
          <span>{reaction.count}</span>
        </button>
      ))}
      <div className="relative inline-flex items-center gap-1">
        <button
          type="button"
          aria-label={t("commentAddReaction")}
          aria-expanded={pickerOpen}
          onClick={() => setPickerOpen(open => !open)}
          className="inline-flex h-6 min-w-6 cursor-pointer items-center justify-center rounded-full border border-divider/80 bg-surface-subtle/40 px-1.5 text-dense text-muted transition-colors hover:border-border-strong hover:bg-surface-subtle hover:text-ink"
        >
          <span aria-hidden="true">+☺</span>
        </button>
        {pickerOpen && (
          <div
            role="group"
            aria-label={t("commentAddReaction")}
            className="inline-flex items-center gap-0.5 rounded-full border border-divider bg-surface px-1.5 py-0.5 shadow-(--shadow-popover)"
          >
            {QUICK_REACTION_EMOJIS.map(emoji => (
              <button
                key={emoji}
                type="button"
                aria-label={t("commentReactionToggle", { emoji })}
                onClick={() => {
                  handleToggle(emoji);
                  setPickerOpen(false);
                }}
                className="inline-flex size-6 cursor-pointer items-center justify-center rounded-full text-body transition-transform hover:scale-110 hover:bg-surface-subtle"
              >
                {emoji}
              </button>
            ))}
          </div>
        )}
      </div>
    </div>
  );
}

function LiveComment({
  comment,
  isRoot = false,
  embedded = false,
  onToggleResolve,
  resolvePending = false,
  ...context
}: Context & {
  comment: Comment;
  isRoot?: boolean;
  embedded?: boolean;
  onToggleResolve?: (resolved: boolean) => void;
  resolvePending?: boolean;
}) {
  const api = useApi();
  const { id, slug, role } = useWorkspace();
  const { me } = useAuth();
  const remove = useDeleteCommentMutation(api, id);
  const pin = usePinCommentMutation(api, id);
  const tray = useOptionalAnnotationTray();
  const { copy: writeClipboard } = useCopy();
  const articleRef = useRef<HTMLElement>(null);
  const bodyRef = useRef<HTMLDivElement>(null);
  const [selectedQuote, setSelectedQuote] = useState<string | null>(null);
  const [copiedNotice, setCopiedNotice] = useState<string>();
  const [pinError, setPinError] = useState<string>();
  const [action, setAction] = useState<"reply" | "edit" | "delete">();
  const canManage = role === "owner" || role === "admin" ||
    (comment.author.type === "member" && comment.author.id === me.user.id);
  const close = () => setAction(undefined);
  const author = actorLabel(comment.author, context.membersReady ? context.members : undefined, context.membersTruncated, context.agents);
  const authorAgent = comment.author.type === "agent" ? findById(context.agents, comment.author.id) : undefined;
  const authorMember = comment.author.type === "member" ? findMember(context.members, comment.author.id) : undefined;
  const highlighted = context.highlightedCommentId === comment.id;

  useEffect(() => {
    if (!highlighted) return;
    articleRef.current?.scrollIntoView?.({ behavior: "smooth", block: "center" });
  }, [highlighted]);

  useEffect(() => {
    if (!copiedNotice) return;
    const timer = window.setTimeout(() => setCopiedNotice(undefined), 1800);
    return () => window.clearTimeout(timer);
  }, [copiedNotice]);

  function copyWithNotice(value: string, label: string) {
    void writeClipboard(value).then(ok => {
      if (ok) setCopiedNotice(label);
    });
  }

  function commentPermalink() {
    const base = context.issueIdentifier
      ? paths.issue(slug, context.issueIdentifier)
      : (typeof window !== "undefined" ? window.location.pathname : paths.issue(slug, context.issueId));
    const origin = typeof window !== "undefined" ? window.location.origin : "";
    return `${origin}${base}#comment-${comment.id}`;
  }

  function togglePin() {
    setPinError(undefined);
    const pinned = comment.pinnedAt === null;
    void pin.mutateAsync({ issueId: context.issueId, commentId: comment.id, pinned })
      .catch((cause: unknown) => setPinError(describeError(cause, { pinned_comment_limit: "commentPinLimitError" })));
  }

  const pinLimitReached = comment.pinnedAt === null && (context.pinnedCount ?? 0) >= COMMENT_PIN_LIMIT;
  const pinnedBy = comment.pinnedBy
    ? actorLabel(comment.pinnedBy, context.membersReady ? context.members : undefined, context.membersTruncated, context.agents)
    : undefined;

  const menuItems: MenuItem[] = [
    ...(context.pinnedCount !== undefined ? [{
      id: "pin",
      label: t(comment.pinnedAt ? "commentActionUnpin" : "commentActionPin"),
      disabled: pinLimitReached || pin.isPending,
      description: pinLimitReached ? t("commentPinLimitReached", { limit: COMMENT_PIN_LIMIT }) : undefined,
      onSelect: togglePin,
    }] : []),
    {
      id: "copy-text",
      label: t("commentActionCopyText"),
      separatorBefore: context.pinnedCount !== undefined,
      onSelect: () => copyWithNotice(comment.body, t("commentTextCopied")),
    },
    {
      id: "copy-link",
      label: t("commentActionCopyLink"),
      onSelect: () => copyWithNotice(commentPermalink(), t("commentLinkCopied")),
    },
    ...(context.onCreateSubtaskFromComment ? [{
      id: "create-subtask",
      label: t("commentActionCreateSubtask"),
      onSelect: () => context.onCreateSubtaskFromComment?.(comment),
    }] : []),
    ...(canManage ? [
      {
        id: "edit",
        label: t("issueEditComment"),
        separatorBefore: true,
        onSelect: () => setAction("edit"),
      },
      {
        id: "delete",
        label: t("issueDeleteComment"),
        danger: true,
        onSelect: () => {
          remove.reset();
          setAction("delete");
        },
      },
    ] : []),
  ];

  function checkSelection() {
    const container = bodyRef.current;
    if (!container || typeof window === "undefined" || typeof window.getSelection !== "function") return;
    const selection = window.getSelection();
    if (!selection || selection.isCollapsed) {
      return;
    }
    const text = selection.toString().trim();
    if (!text) return;
    if (!nodeInsideElement(container, selection.anchorNode) || !nodeInsideElement(container, selection.focusNode)) {
      return;
    }
    setSelectedQuote(text);
  }

  return <article
    ref={articleRef}
    id={`comment-${comment.id}`}
    data-highlighted={highlighted ? "true" : undefined}
    className={`group/comment grid min-w-0 gap-2 transition-shadow ${
      embedded
        ? (highlighted ? "rounded-control p-2 ring-2 ring-action/60 bg-info-surface/20" : "")
        : `rounded-panel border bg-surface p-3 shadow-(--shadow-card) ${highlighted ? "border-action/60 ring-2 ring-action/50 bg-info-surface/15" : "border-divider"}`
    }`}
  >
    <header className="flex flex-wrap items-center gap-x-2.5 gap-y-1 text-caption text-muted">
      <span className="inline-flex min-w-0 items-center gap-1.5">
        {author !== t("issueMemberUnavailable") &&
          <Avatar
            name={author}
            kind={comment.author.type === "agent" ? "agent" : "member"}
            avatar={authorAgent?.avatar ?? authorMember?.avatar}
            seed={comment.author.id}
            isChiefOfStaff={authorAgent?.isChiefOfStaff}
            size="xs"
          />}
        <span className="font-medium text-ink wrap-anywhere">{author}</span>
      </span>
      <IssueTime value={comment.createdAt} />
      {comment.isNote && <Badge>{t("issueCommentNote")}</Badge>}
      {isRoot && comment.resolvedAt && <Badge tone="success">{t("commentResolvedBadge")}</Badge>}
      {comment.pinnedAt && <span title={pinnedBy ? t("commentPinnedBy", { name: pinnedBy }) : undefined}>
        <Badge tone="neutral"><PinIcon className="size-3 shrink-0" />{t("commentPinnedBadge")}</Badge>
      </span>}
      <CommentSteering steering={comment.steering} />
      {copiedNotice && (
        <span role="status" className="rounded-full bg-surface-subtle px-2 py-0.5 text-dense text-muted">
          {copiedNotice}
        </span>
      )}
      {pinError && <span role="alert" className="text-dense text-danger-ink">{pinError}</span>}
      {!action && (
        <div className="ms-auto flex items-center gap-0.5">
          <Button variant="ghost" size="sm" className="min-h-6 px-2 text-caption" onClick={() => setAction("reply")}>
            {t("issueReply")}
          </Button>
          {isRoot && onToggleResolve && (
            <Button
              variant="ghost"
              size="sm"
              className="min-h-6 px-2 text-caption"
              loading={resolvePending}
              onClick={() => onToggleResolve(!comment.resolvedAt)}
            >
              {t(comment.resolvedAt ? "commentReopenAction" : "commentResolveAction")}
            </Button>
          )}
          <Menu
            label={t("commentMoreActions")}
            align="end"
            items={menuItems}
            triggerClassName="min-h-6! px-1.5! text-muted"
            icon={<MoreHorizontalIcon />}
          />
        </div>
      )}
    </header>
    {action === "edit" ? <EditComment {...context} comment={comment} close={close} /> : <>
      <div
        ref={bodyRef}
        data-comment-body={comment.id}
        onMouseUp={checkSelection}
        onKeyUp={checkSelection}
        className="min-w-0"
      >
        <Markdown source={comment.body} slug={slug} members={context.members} agents={context.agents} membersReady={context.membersReady} membersTruncated={context.membersTruncated} apiBase={context.apiBase} />
      </div>
      {selectedQuote && tray && (
        <CommentSelectionBubble
          key={selectedQuote}
          commentId={comment.id}
          quote={selectedQuote}
          authorLabel={author}
          replyRootId={comment.rootId ?? comment.id}
          defaultAgentId={comment.author.type === "agent" ? comment.author.id : undefined}
          onAdd={entry => tray.addAnnotation(entry)}
          onDismiss={() => {
            setSelectedQuote(null);
            window.getSelection?.()?.removeAllRanges?.();
          }}
        />
      )}
      {comment.attachments.length > 0 && <AttachmentLinks files={comment.attachments} apiBase={context.apiBase} compact />}
      {!action && (
        <div className="flex flex-wrap items-center justify-end gap-2 pt-0.5">
          <CommentReactionsBar issueId={context.issueId} comment={comment} />
        </div>
      )}
      {action === "reply" && <NewComment {...context} replyToId={comment.id} close={close} />}
      {action === "delete" && <ConfirmDialog title={t("issueConfirmDeleteComment")} cancelLabel={t("cancel")}
        pending={remove.isPending} error={remove.isError ? errorMessage(remove.error) : undefined} onClose={close}
        onConfirm={() => {
          void remove.mutateAsync({ issueId: context.issueId, id: comment.id }).then(close).catch(() => undefined);
        }}>
        <p className="text-muted">{t("issueDeleteCommentWarning")}</p>
      </ConfirmDialog>}
    </>}
  </article>;
}

function CommentThreadBody({ root, replies, afterComment, footer, ...context }: ThreadProps) {
  const api = useApi();
  const { id: wsId } = useWorkspace();
  const resolveMutation = useResolveCommentMutation(api, wsId);
  const targetsThisThread = Boolean(
    context.highlightedCommentId &&
    (root?.id === context.highlightedCommentId || replies.some(reply => reply.id === context.highlightedCommentId)),
  );
  const [expanded, setExpanded] = useState(targetsThisThread);
  const [threadReplying, setThreadReplying] = useState(false);

  useEffect(() => {
    if (targetsThisThread) setExpanded(true);
  }, [targetsThisThread]);

  const isResolved = Boolean(root && !root.deleted && root.resolvedAt);
  const rootAuthor = root
    ? actorLabel(root.author, context.membersReady ? context.members : undefined, context.membersTruncated, context.agents)
    : "";

  function handleResolve(resolved: boolean) {
    if (!root) return;
    if (typeof (api as { resolveComment?: unknown }).resolveComment !== "function") return;
    resolveMutation.mutate(
      { issueId: context.issueId, commentId: root.id, resolved },
      {
        onSuccess: () => {
          if (resolved) setExpanded(false);
        },
      },
    );
  }

  if (root && isResolved && !expanded) {
    const firstLine = root.body.split(/\r?\n/u).find(line => line.trim())?.trim() ?? "";
    return (
      <div
        data-resolved-thread={root.id}
        className="flex flex-wrap items-center justify-between gap-2 rounded-panel border border-divider/80 bg-surface-subtle/55 px-3 py-2 text-caption"
      >
        <div className="flex min-w-0 flex-1 flex-wrap items-center gap-2">
          <Badge tone="success">{t("commentResolvedBadge")}</Badge>
          <span className="font-medium text-ink">{rootAuthor}</span>
          {firstLine && <span className="min-w-0 flex-1 truncate text-muted">{firstLine}</span>}
          {replies.length > 0 && (
            <span className="shrink-0 text-muted">
              · {t("commentResolvedRepliesCount", { count: replies.length })}
            </span>
          )}
        </div>
        <div className="flex shrink-0 items-center gap-1">
          <Button variant="ghost" size="sm" onClick={() => setExpanded(true)}>
            {t("commentResolvedExpand")}
          </Button>
          <Button
            variant="ghost"
            size="sm"
            loading={resolveMutation.isPending}
            onClick={() => handleResolve(false)}
          >
            {t("commentReopenAction")}
          </Button>
        </div>
      </div>
    );
  }

  return <div role={afterComment ? "region" : undefined} aria-label={afterComment ? t("issueRunCommentThread") : undefined}
    className={afterComment ? "grid gap-3 rounded-panel border border-divider bg-surface p-3" : undefined}>
    {root && isResolved && expanded && (
      <div
        data-resolved-thread={root.id}
        className="mb-2 flex flex-wrap items-center justify-between gap-2 rounded-control border border-success-ink/25 bg-success-surface/50 px-3 py-1.5 text-caption"
      >
        <div className="flex items-center gap-2">
          <Badge tone="success">{t("commentResolvedBadge")}</Badge>
          {replies.length > 0 && (
            <span className="text-muted">{t("commentResolvedRepliesCount", { count: replies.length })}</span>
          )}
        </div>
        <div className="flex items-center gap-1">
          <Button variant="ghost" size="sm" onClick={() => setExpanded(false)}>
            {t("commentResolvedCollapse")}
          </Button>
          <Button
            variant="ghost"
            size="sm"
            loading={resolveMutation.isPending}
            onClick={() => handleResolve(false)}
          >
            {t("commentReopenAction")}
          </Button>
        </div>
      </div>
    )}
    {root && !root.deleted ? (
      <LiveComment
        {...context}
        comment={root}
        embedded={!!afterComment}
        isRoot
        onToggleResolve={handleResolve}
        resolvePending={resolveMutation.isPending}
      />
    ) : (
      <div className="flex flex-wrap gap-3 text-caption text-muted">
        <p>{t(root ? "issueCommentDeleted" : "issueCommentRootUnavailable")}</p>
        {root && <IssueTime value={root.createdAt} />}
      </div>
    )}
    {root && !root.deleted && afterComment?.(root)}
    {replies.length > 0 && <ol className="mt-3 grid gap-4 border-s border-divider ps-4">
      {replies.map(reply => <li key={reply.id} className={afterComment ? "grid gap-2" : undefined}>
        <LiveComment {...context} comment={reply} embedded={!!afterComment} />
        {afterComment?.(reply)}
      </li>)}
    </ol>}
    {replies.length > 0 && root && !root.deleted && !afterComment && (
      <div className="mt-2 border-s border-divider ps-4">
        {threadReplying ? (
          <NewComment {...context} replyToId={root.id} compact close={() => setThreadReplying(false)} />
        ) : (
          <button
            type="button"
            onClick={() => setThreadReplying(true)}
            className="w-full cursor-pointer rounded-control border border-divider/80 bg-surface-subtle/40 px-3 py-1.5 text-start text-caption text-muted transition-colors hover:border-border-strong hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action"
          >
            {t("commentReplyInThread")}
          </button>
        )}
      </div>
    )}
    {footer}
  </div>;
}

export function CommentThread(props: ThreadProps) {
  const inheritedTray = useOptionalAnnotationTray();
  const localTray = useAnnotationTrayState();
  if (inheritedTray) {
    return <CommentThreadBody {...props} />;
  }
  return (
    <CommentAnnotationTrayProvider value={localTray}>
      <div className="grid gap-3">
        <CommentThreadBody {...props} />
        <CommentAnnotationTray issueId={props.issueId} agents={props.agents} tray={localTray} />
      </div>
    </CommentAnnotationTrayProvider>
  );
}
