"use client";

import {
  commentsQueryOptions, deliverableDownloadUrl, invalidateIssueReviewState, issueDeliverablesQueryOptions,
  issueReviewsQuery, paths, statusesQueryOptions, workflowQueryOptions,
  type IssueReview, type Member, type PendingReviews, type ReviewDecisionInput,
} from "@baton/core";
import { Badge, Button, Callout, Field, Select, Textarea } from "@baton/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";
import { LoadFeedback } from "../shared/load-feedback";
import { Markdown } from "../shared/markdown";
import { statusLabel } from "../shared/status-label";
import { ChatMessageAttachments } from "./chat-attachments";

type Review = PendingReviews["reviews"][number];

export default function ChatIssueReviewCard({ review, viewerId, members }: {
  review: Review;
  viewerId: string;
  members: readonly Member[];
}) {
  const api = useApi();
  const { id, slug } = useWorkspace();
  const history = useQuery(issueReviewsQuery(api, id, review.issueId));
  const round = history.data?.reviews.find(item =>
    item.id === review.id && item.state === "pending" && item.reviewerId === viewerId);
  if (history.isSuccess && !round) return null;
  return (
    <section aria-label={t("reviewTitle")} className="grid min-w-0 gap-2.5 rounded-control border border-divider bg-surface px-3 py-3">
      <header className="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-1">
        <NavigationLink href={paths.issue(slug, review.identifier)}
          className="min-w-0 wrap-anywhere text-control font-medium text-action hover:underline">
          <span className="text-muted">{review.identifier}</span>{" "}{review.title}
        </NavigationLink>
        <div className="flex flex-wrap items-center gap-1.5 text-caption text-muted">
          <span>{t("reviewVersion", { round: review.round })}</span>
          <Badge tone="info">{t("reviewPending")}</Badge>
        </div>
      </header>
      <LoadFeedback queries={[history]} />
      {history.isSuccess && round && <ReviewDelivery key={round.id} round={round} members={members} />}
    </section>
  );
}

function ReviewDelivery({ round, members }: { round: IssueReview; members: readonly Member[] }) {
  const api = useApi();
  const { id, slug } = useWorkspace();
  const client = useQueryClient();
  const [returning, setReturning] = useState(false);
  const comments = useQuery({ ...commentsQueryOptions(api, id, round.issueId), enabled: Boolean(round.commentId) });
  const deliverables = useQuery(issueDeliverablesQueryOptions(api, id, round.issueId));
  const deliveryQueries = round.commentId ? [comments, deliverables] : [deliverables];
  const attachments = comments.data?.comments.find(comment => comment.id === round.commentId)?.attachments ?? [];
  const files = deliverables.data?.deliverables ?? [];
  const decision = useMutation({
    mutationFn: (input: ReviewDecisionInput) => api.decideIssueReview(round.issueId, round.id, input),
    onSettled: () => invalidateIssueReviewState(client, id, round.issueId),
  });
  const processing = Boolean(round.processingUntil && Date.parse(round.processingUntil) > Date.now());
  const ready = !processing && deliveryQueries.every(query => query.isSuccess);
  const busy = decision.isPending;
  return (
    <>
      {round.delivery && (
        <Markdown source={round.delivery} slug={slug} members={members} apiBase={api.baseUrl} />
      )}
      <ChatMessageAttachments files={attachments} />
      {files.length > 0 && (
        <ul aria-label={t("reviewFrozenDeliverables")} className="grid gap-1 text-caption">
          {files.map(file => (
            <li key={file.id} className="wrap-anywhere">
              <a href={deliverableDownloadUrl(api.baseUrl ?? "", file.id, file.currentVersion)}
                className="text-action underline" target="_blank" rel="noopener noreferrer">
                {file.currentFilename || file.title}
              </a>
            </li>
          ))}
        </ul>
      )}
      <LoadFeedback queries={deliveryQueries} />
      {processing && <p role="status" className="text-caption text-muted">{t("deliveryProcessing")}</p>}
      {decision.isError && <Callout tone="warning" role="alert">{errorMessage(decision.error)}</Callout>}
      {returning ? (
        <ReturnReviewForm round={round} busy={busy} disabled={!ready} onCancel={() => setReturning(false)}
          onReturn={(reason, backStatusKey) => decision.mutate({ state: "returned", reason, backStatusKey })} />
      ) : (
        <div className="flex flex-wrap gap-2">
          <Button size="sm" loading={busy} disabled={!ready} onClick={() => decision.mutate({ state: "approved" })}>
            {t("reviewApprove")}
          </Button>
          <Button size="sm" variant="secondary" disabled={busy || !ready} onClick={() => setReturning(true)}>
            {t("reviewReturn")}
          </Button>
        </div>
      )}
    </>
  );
}

function ReturnReviewForm({ round, busy, disabled, onCancel, onReturn }: {
  round: IssueReview;
  busy: boolean;
  disabled: boolean;
  onCancel: () => void;
  onReturn: (reason: string, back: string) => void;
}) {
  const api = useApi();
  const { id } = useWorkspace();
  const [reason, setReason] = useState("");
  const [selectedBack, setSelectedBack] = useState<string>();
  const chooseBack = !round.backStatusKey;
  const workflow = useQuery({ ...workflowQueryOptions(api, id, round.workflowId), enabled: chooseBack });
  const statuses = useQuery({ ...statusesQueryOptions(api, id), enabled: chooseBack });
  const steps = workflow.data?.steps ?? [];
  const gate = steps.find(step => step.statusKey === round.statusKey);
  const options = (statuses.data?.statuses ?? []).filter(status => gate &&
    (status.category === "started" || status.category === "unstarted") &&
    status.key !== "backlog" && status.key !== "blocked" &&
    steps.some(step => step.statusKey === status.key && step.position < gate.position && !step.requiresReview));
  const back = round.backStatusKey ?? selectedBack ?? options[0]?.key ?? "";
  return (
    <form className="grid gap-2" onSubmit={event => {
      event.preventDefault();
      if (!disabled && !busy && reason.trim() && back) onReturn(reason.trim(), back);
    }}>
      <Field label={t("reviewReason")}>
        {props => <Textarea {...props} value={reason} onChange={event => setReason(event.currentTarget.value)}
          rows={2} maxLength={8000} disabled={busy} required autoFocus />}
      </Field>
      {chooseBack && <LoadFeedback queries={[workflow, statuses]} />}
      {chooseBack && options.length > 0 && (
        <Field label={t("reviewBack")}>
          {props => <Select {...props} value={back} onChange={event => setSelectedBack(event.currentTarget.value)} disabled={busy}>
            {options.map(status => <option key={status.key} value={status.key}>{statusLabel(status)}</option>)}
          </Select>}
        </Field>
      )}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" size="sm" loading={busy} disabled={disabled || !back || !reason.trim()}>{t("reviewReturn")}</Button>
        <Button size="sm" variant="ghost" disabled={busy} onClick={onCancel}>{t("cancel")}</Button>
      </div>
    </form>
  );
}
