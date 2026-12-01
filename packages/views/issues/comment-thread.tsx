import {
  activeIssueRunsQueryOptions, adoptCommentRevision, generateClientOpId, parseBusyRunConflict, paths, useCreateCommentMutation, useDeleteCommentMutation,
  useUpdateCommentMutation,
  type Agent, type BusyRunConflict, type Comment, type CreateCommentInput, type CreateCommentResponse, type Member,
} from "@baton/core";
import { Avatar, Badge, Button, Callout, CloseIcon, ConfirmDialog } from "@baton/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useRef, useState } from "react";
import { errorMessage } from "../shared/error-message";
import { t } from "../i18n";
import { useAuth } from "../platform/auth-context";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { runWaitLabel } from "../runs/run-display";
import { AttachmentLinks } from "./attachment-list";
import { BusyRunDialog } from "./busy-run-dialog";
import { CommentEditor } from "./comment-editor";
import { useRevisionSave } from "./conflict-dialog";
import { actorLabel, IssueTime } from "./issue-display";
import { Markdown } from "../shared/markdown";
import { findById, findMember } from "../shared/actor-directory";
import { agentName } from "../shared/actor-options";

type Context = { issueId: string; agents?: readonly Agent[]; members: readonly Member[]; membersReady: boolean; membersTruncated?: boolean; apiBase: string };
type Receipt = Pick<CreateCommentResponse, "triggeredRuns" | "runInputs">;

export function NewComment({ issueId, agents, members, membersReady, membersTruncated, replyToId, close, compact }: Context & {
  replyToId?: string; close?: () => void; compact?: boolean;
}) {
  const api = useApi();
  const { id, slug } = useWorkspace();
  const send = useCreateCommentMutation(api, id);
  const [generation, setGeneration] = useState(0);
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
    {(!replyToId || !receipt) && <CommentEditor key={generation} issueId={issueId} members={members} membersReady={membersReady} membersTruncated={membersTruncated}
      label={t(replyToId ? "issueReplyBody" : "issueCommentBody")} comment="create" compact={compact}
      submitLabel={t("issueSend")} autoFocus={!!replyToId}
      pending={send.isPending} error={busy ? undefined : error} onCancel={close}
      onDraftChange={() => { attempt.current = null; }}
      onSubmit={(body, attachmentIds) => {
        const nextInput = attempt.current ?? {
          body, replyToId, attachmentIds, client_op_id: generateClientOpId(),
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

function LiveComment({ comment, ...context }: Context & { comment: Comment }) {
  const api = useApi();
  const { id, slug, role } = useWorkspace();
  const { me } = useAuth();
  const remove = useDeleteCommentMutation(api, id);
  const [action, setAction] = useState<"reply" | "edit" | "delete">();
  const canManage = role === "owner" || role === "admin" ||
    (comment.author.type === "member" && comment.author.id === me.user.id);
  const close = () => setAction(undefined);
  const author = actorLabel(comment.author, context.membersReady ? context.members : undefined, context.membersTruncated, context.agents);
  const authorAgent = comment.author.type === "agent" ? findById(context.agents, comment.author.id) : undefined;
  const authorMember = comment.author.type === "member" ? findMember(context.members, comment.author.id) : undefined;
  return <article id={`comment-${comment.id}`} className="grid min-w-0 gap-2 rounded-panel border border-divider bg-surface p-3 shadow-(--shadow-card)">
    <header className="flex flex-wrap items-baseline gap-x-3 gap-y-1 text-caption text-muted">
      <span className="inline-flex min-w-0 items-center gap-1.5 self-center">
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
    </header>
    {action === "edit" ? <EditComment {...context} comment={comment} close={close} /> : <>
      <Markdown source={comment.body} slug={slug} members={context.members} agents={context.agents} membersReady={context.membersReady} membersTruncated={context.membersTruncated} apiBase={context.apiBase} />
      {comment.attachments.length > 0 && <AttachmentLinks files={comment.attachments} apiBase={context.apiBase} compact />}
      {!action && <div className="flex flex-wrap gap-1">
        <Button variant="ghost" size="sm" onClick={() => setAction("reply")}>{t("issueReply")}</Button>
        {canManage && <>
          <Button variant="ghost" size="sm" onClick={() => setAction("edit")}>{t("issueEditComment")}</Button>
          <Button variant="ghost" size="sm" className="hover:bg-danger-surface! hover:text-danger-ink!" onClick={() => {
            remove.reset();
            setAction("delete");
          }}>{t("issueDeleteComment")}</Button>
        </>}
      </div>}
      {action === "reply" && <NewComment {...context} replyToId={comment.id} close={close} />}
      {action === "delete" && <ConfirmDialog title={t("issueConfirmDeleteComment")} cancelLabel={t("cancel")}
        pending={remove.isPending} error={remove.isError ? errorMessage(remove.error) : undefined} onClose={close}
        onConfirm={() => remove.mutate({ issueId: context.issueId, id: comment.id }, { onSuccess: close })}>
        <p className="text-muted">{t("issueDeleteCommentWarning")}</p>
      </ConfirmDialog>}
    </>}
  </article>;
}

export function CommentThread({ root, replies, ...context }: Context & { root?: Comment; replies: readonly Comment[] }) {
  return <>
    {root && !root.deleted ? <LiveComment {...context} comment={root} /> :
      <div className="flex flex-wrap gap-3 text-caption text-muted">
        <p>{t(root ? "issueCommentDeleted" : "issueCommentRootUnavailable")}</p>
        {root && <IssueTime value={root.createdAt} />}
      </div>}
    {replies.length > 0 && <ol className="mt-3 grid gap-4 border-s border-divider ps-4">
      {replies.map(reply => <li key={reply.id}><LiveComment {...context} comment={reply} /></li>)}
    </ol>}
  </>;
}
