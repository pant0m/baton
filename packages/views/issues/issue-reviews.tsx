"use client";

import {
  deliverableDownloadUrl,
  invalidateIssueReviewState,
  issueReviewsQuery, issuePullRequestsQueryOptions, projectResourcesQueryOptions,
  issueRunsInfiniteQueryOptions,
  paths,
  projectsQueryOptions,
  resolveIssueWorkflow,
  reviewDiffQueryOptions,
  squadsQueryOptions,
  workKeys,
  workflowsQueryOptions,
  type Agent,
  type IssueDetail,
  type IssueReviews,
  type Member,
  type ReviewDecisionInput,
  type ReviewDeliveryInput,
  type ReviewLineComment,
  type Run,
  type RunEvidence,
  type Squad,
  type Status,
  type WorkflowStep,
} from "@baton/core";
import { Badge, Button, buttonClassName, Callout, ConfirmDialog, Field, Select, Textarea } from "@baton/ui";
import { useInfiniteQuery, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { errorMessage } from "../shared/error-message";
import { t } from "../i18n";
import { useAuth } from "../platform/auth-context";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { RunPrLink } from "../runs/run-display";
import { RunEvidenceBadge, runEvidenceReviewNote } from "../shared/run-evidence";
import { Markdown } from "../shared/markdown";
import { statusKeyLabel, statusLabel } from "../shared/status-label";
import { memberName } from "./issue-display";
import { LoadFeedback } from "../shared/load-feedback";
import { ReviewDeliveryFields } from "./review-delivery-fields";
import { LocalMergeCommand, ReviewDiffPanel } from "./review-diff-panel";
import { useWorkspaceIssueTypes } from "./use-issue-types";
import { findById } from "../shared/actor-directory";

function resolveStatusLabel(statuses: readonly Status[], key: string): string {
  const found = statuses.find((status) => status.key === key);
  return found ? statusLabel(found) : statusKeyLabel(key);
}

type Round = IssueReviews["reviews"][number];
const stateLabels = {
  pending: "reviewPending",
  approved: "reviewApproved",
  returned: "reviewReturned",
  cancelled: "reviewCancelled",
  unknown: "reviewUnknown",
} as const;

function RoundLineComments({ comments }: { comments: readonly ReviewLineComment[] }) {
  return (
    <ul className="grid gap-1.5">
      {comments.map((comment) => {
        const lineLabel =
          comment.endLineNumber && comment.endLineNumber > comment.lineNumber
            ? `${comment.lineNumber}–${comment.endLineNumber}`
            : comment.lineNumber;
        return (
          <li
            key={comment.id}
            className="grid gap-1 rounded-control border border-divider/80 bg-surface px-2.5 py-1.5 text-caption text-ink"
          >
            <div className="flex flex-wrap items-center gap-1.5">
              <span className="font-mono font-medium">
                {t("reviewDiffCommentAnchor", { file: comment.filePath, line: lineLabel })}
              </span>
              <Badge tone="neutral">
                {t(comment.lineSide === "old" ? "reviewDiffCommentSideOld" : "reviewDiffCommentSideNew")}
              </Badge>
            </div>
            <p className="whitespace-pre-wrap wrap-anywhere">{comment.body}</p>
          </li>
        );
      })}
    </ul>
  );
}

function RoundDetails({
  round,
  members,
  agents,
  squads,
  prUrl,
  apiBase,
  expanded = false,
  showPatch = false,
  evidence,
}: {
  round: Round;
  members: readonly Member[];
  agents?: readonly Agent[];
  squads?: readonly Squad[];
  prUrl?: string;
  evidence?: RunEvidence | null;
  apiBase: string;
  expanded?: boolean;
  showPatch?: boolean;
}) {
  const { slug, id: workspaceId } = useWorkspace();
  const api = useApi();
  const diff = useQuery({
    ...reviewDiffQueryOptions(api, workspaceId, round.issueId, round.id, !showPatch),
    enabled: expanded,
    retry: false,
  });
  const comments = expanded ? diff.data?.lineComments ?? round.lineComments : [];
  const submitter =
    round.submittedBy.type === "member"
      ? memberName(round.submittedBy.id, members)
      : (findById(agents, round.submittedBy.id)?.name ?? round.submittedBy.id);
  const frozenDeliverables = round.frozenDeliverables ?? [];
  return (
    <div id={`review-${round.id}`} className="grid scroll-mt-4 gap-2">
      <p className="text-caption text-muted">
        {t("reviewPeople", { submitter, reviewer: memberName(round.reviewerId, members) })}
      </p>
      {round.squadId && (
        <p className="text-caption">
          {t("reviewSquad")} ·{" "}
          <NavigationLink href={paths.squad(slug, round.squadId)}>
            {findById(squads, round.squadId)?.name ?? round.squadId}
          </NavigationLink>
        </p>
      )}
      {([
        [t("reviewStepCriteria"), round.stepCriteria],
        [t("reviewFrozenCriteria"), round.issueCriteria],
        [t("reviewDelivery"), round.delivery],
        [t("reviewDecisionReason"), round.reason],
      ] as const)
        .filter((entry): entry is readonly [string, string] => Boolean(entry[1]))
        .map(([label, text]) => (
          <div key={label} className="grid gap-1">
            <p className="text-caption font-medium text-muted">{label}</p>
            <Markdown source={text} slug={slug} members={members} agents={agents} squads={squads} />
          </div>
        ))}
      {comments.length > 0 && (
        <div className="grid gap-1">
          <p className="text-caption font-medium text-muted">{t("reviewDiffCommentLabel")}</p>
          <RoundLineComments comments={comments} />
        </div>
      )}
      {frozenDeliverables.length > 0 && (
        <div className="grid gap-1.5 rounded-control border border-divider bg-surface-subtle/40 p-2.5">
          <p className="text-caption font-medium text-muted">{t("reviewFrozenDeliverables")}</p>
          <ul className="grid gap-1.5">
            {frozenDeliverables.map((snap, index) => {
              const displayTitle = snap.title || snap.filename || snap.slotKey || snap.deliverableId;
              return (
                <li
                  key={`${snap.deliverableId || index}-v${snap.version}`}
                  className="flex flex-wrap items-center justify-between gap-2 rounded-control border border-divider/70 bg-surface px-2.5 py-1.5 text-caption"
                >
                  <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                    <span className="font-medium text-ink wrap-anywhere">{displayTitle}</span>
                    {snap.slotKey && (
                      <code className="rounded-control border border-divider bg-surface-subtle px-1 py-0.2 font-mono text-dense text-muted">
                        {snap.slotKey}
                      </code>
                    )}
                    <Badge tone="success">{t("docRevisionBadge", { revision: snap.version })}</Badge>
                    {snap.docId && (
                      <NavigationLink
                        href={paths.doc(slug, snap.docId)}
                        className="text-dense font-medium text-action"
                      >
                        {t("deliverableDocRevisionRef", { revision: snap.docRevision ?? 1 })}
                      </NavigationLink>
                    )}
                  </div>
                  {snap.deliverableId ? (
                    <a
                      href={deliverableDownloadUrl(apiBase, snap.deliverableId, snap.version)}
                      target="_blank"
                      rel="noopener noreferrer"
                      className={buttonClassName({ variant: "secondary", size: "sm" })}
                    >
                      {t("reviewFrozenDeliverableDownload", { version: snap.version })}
                    </a>
                  ) : snap.externalUrl ? (
                    <a
                      href={snap.externalUrl}
                      target="_blank"
                      rel="noopener noreferrer"
                      className={buttonClassName({ variant: "secondary", size: "sm" })}
                    >
                      {t("reviewFrozenDeliverableDownload", { version: snap.version })}
                    </a>
                  ) : null}
                </li>
              );
            })}
          </ul>
        </div>
      )}
      {round.commentId && (
        <a className="justify-self-start text-caption text-info-ink underline" href={`#comment-${round.commentId}`}>
          {t("reviewSource", { version: round.commentRevision ?? 1 })}
        </a>
      )}
      {(round.runId || prUrl) && (
        <div className="flex flex-wrap items-center gap-2">
          {round.runId && <NavigationLink href={paths.run(slug, round.runId)}>{t("runDetail")}</NavigationLink>}
          <RunEvidenceBadge evidence={evidence} />
          <RunPrLink url={prUrl} />
        </div>
      )}
      {round.automatic && round.state === "approved" && !round.decidedBy && <p>{t("deliveryMergedApproval")}</p>}
      {round.decidedBy && (
        <p className="text-caption">{t("reviewSigned", { reviewer: memberName(round.decidedBy, members) })}</p>
      )}
    </div>
  );
}

function ReviewActions({
  issue,
  round,
  steps,
  statuses,
  members,
  act,
  busy,
  hasPR,
  lineCommentCount = 0,
  evidence,
}: {
  issue: IssueDetail;
  round: Round;
  evidence?: RunEvidence | null;
  steps: readonly WorkflowStep[];
  statuses: readonly Status[];
  members: readonly Member[];
  busy: boolean;
  act: (operation: () => Promise<unknown>) => Promise<void>;
  hasPR: boolean;
  lineCommentCount?: number;
}) {
  const evidenceNote = runEvidenceReviewNote(evidence);
  const api = useApi();
  const { me } = useAuth();
  const { role } = useWorkspace();
  const [reason, setReason] = useState("");
  const [reviewer, setReviewer] = useState(round.reviewerId);
  const [confirmCancel, setConfirmCancel] = useState(false);
  const gate = steps.find((s) => s.statusKey === round.statusKey);
  const earlier = steps.filter(
    (s) =>
      gate &&
      s.position < gate.position &&
      !s.requiresReview &&
      !["backlog", "blocked"].includes(s.statusKey) &&
      ["started", "unstarted"].includes(statuses.find((status) => status.key === s.statusKey)?.category ?? ""),
  );
  const [back, setBack] = useState(round.backStatusKey ?? earlier[0]?.statusKey ?? "");
  const canSign = round.reviewerId === me.user.id || (round.automatic && (role === "admin" || role === "owner"));
  const isCreator = issue.creator.type === "member" && issue.creator.id === me.user.id;
  const canCancel = canSign || role === "admin" || role === "owner" || (!round.automatic && isCreator);
  const eligibleReviewers = members.filter((member) =>
    member.userId === round.reviewerId || round.submittedBy.type !== "member" || member.userId !== round.submittedBy.id);
  const hasReason = reason.trim().length > 0;
  const canReturn = (hasReason || lineCommentCount > 0) && Boolean(back);
  function decide(state: ReviewDecisionInput["state"], approveOnly?: boolean) {
    return act(() =>
      api.decideIssueReview(round.issueId, round.id, {
        state, approveOnly,
        reason,
        backStatusKey: state === "returned" ? back : undefined,
      }),
    );
  }
  return (
    <fieldset disabled={busy} className="grid gap-3">
      {(canSign || canCancel) && (
        <Field label={t("reviewReason")} hint={!hasReason && lineCommentCount === 0 ? t("reviewReasonHint") : undefined}>
          {(p) => <Textarea {...p} value={reason} onChange={(e) => setReason(e.target.value)} />}
        </Field>
      )}
      {canSign && !round.backStatusKey && (
        <Field label={t("reviewBack")}>
          {(p) => (
            <Select {...p} value={back} onChange={(e) => setBack(e.target.value)}>
              {earlier.map((s) => (
                <option key={s.statusKey} value={s.statusKey}>
                  {resolveStatusLabel(statuses, s.statusKey)}
                </option>
              ))}
            </Select>
          )}
        </Field>
      )}
      {(canSign || canCancel) && (
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1.5">
          {canSign && (
            <>
              <Button onClick={() => void decide("approved")}>{t("reviewApprove")}</Button>
              {hasPR && <Button variant="secondary" onClick={() => void decide("approved",true)}>{t("deliveryApproveOnly")}</Button>}
              <Button variant="secondary" disabled={!canReturn} onClick={() => void decide("returned")}>
                {lineCommentCount > 0
                  ? t("reviewReturnWithComments", { count: lineCommentCount })
                  : t("reviewReturn")}
              </Button>
            </>
          )}
          {canCancel && (
            <Button
              variant="ghost"
              className="text-danger-ink! hover:bg-danger-surface!"
              disabled={!hasReason}
              onClick={() => setConfirmCancel(true)}
            >
              {t("reviewCancel")}
            </Button>
          )}
          {canSign && evidenceNote && <p className="basis-full text-caption text-muted">{evidenceNote}</p>}
        </div>
      )}
      {confirmCancel && canCancel && (
        <ConfirmDialog
          title={t("reviewCancelConfirmTitle")}
          confirmLabel={t("reviewCancelConfirmAction")}
          cancelLabel={t("cancel")}
          pending={busy}
          confirmDisabled={!hasReason}
          onClose={() => setConfirmCancel(false)}
          onConfirm={() => {
            void decide("cancelled").then(() => setConfirmCancel(false));
          }}
        >
          <p className="text-muted">{t("reviewCancelConfirmBody")}</p>
        </ConfirmDialog>
      )}
      {(canSign || role === "admin" || role === "owner") && eligibleReviewers.some((member) => member.userId !== round.reviewerId) && (
        <div className="flex flex-wrap items-end gap-2">
          <Field label={t("reviewSigner")}>
            {(p) => (
              <Select {...p} value={reviewer} onChange={(e) => setReviewer(e.target.value)}>
                {eligibleReviewers.map((m) => (
                  <option key={m.userId} value={m.userId}>
                    {memberName(m.userId, members)}
                  </option>
                ))}
              </Select>
            )}
          </Field>
          <Button
            variant="secondary"
            disabled={reviewer === round.reviewerId}
            onClick={() => void act(() => api.reassignIssueReview(round.issueId, round.id, reviewer))}
          >
            {t("reviewReassign")}
          </Button>
        </div>
      )}
    </fieldset>
  );
}

export function IssueReviewPanel({
  issue,
  statuses,
  members,
  agents,
  apiBase = "",
  embedded = false,
}: {
  issue: IssueDetail;
  statuses: readonly Status[];
  members: readonly Member[];
  agents?: readonly Agent[];
  apiBase?: string;
  embedded?: boolean;
}) {
  const api = useApi();
  const effectiveApiBase = apiBase || api.baseUrl || "";
  const ws = useWorkspace();
  const { me } = useAuth();
  const cache = useQueryClient();
  const canAdmin = ws.role === "owner" || ws.role === "admin";
  const projects = useQuery(projectsQueryOptions(api, ws.id));
  const workflows = useQuery(workflowsQueryOptions(api, ws.id));
  const issueTypes = useWorkspaceIssueTypes();
  const project = projects.data?.projects.find((p) => p.id === issue.projectId);
  const resolved = resolveIssueWorkflow(
    { projectId: issue.projectId, issueTypeKey: issue.issueTypeKey, project },
    workflows.data?.workflows,
    issueTypes.data?.issueTypes,
  );
  const steps = resolved.steps ?? [];
  const gates = steps.filter((s) => s.requiresReview);
  const history = useQuery(issueReviewsQuery(api, ws.id, issue.id));
  const rounds = history.data?.reviews ?? [];
  const pending = rounds.find((r) => r.state === "pending");
  const linked = useQuery({...issuePullRequestsQueryOptions(api,ws.id,issue.id),enabled:rounds.some(r => r.automatic)});
  const resourceProject = useQuery({...projectResourcesQueryOptions(api,ws.id,issue.projectId ?? ""),enabled:Boolean(rounds.some(r => r.automatic) && issue.projectId)});
  const linkedPRs = linked.data?.pullRequests ?? [];
  const usesPR = linkedPRs.some(pr => pr.linkSource === "ship") || (linkedPRs.length>0 && resourceProject.data?.resources.some(r => "autoPr" in r.ref && r.ref.autoPr));
  const processing = Boolean(pending?.processingUntil && Date.parse(pending.processingUntil) > Date.now());
  const previous = pending && rounds[1]?.state === "returned" ? rounds[1] : undefined;
  const previousDiff = useQuery({
    ...reviewDiffQueryOptions(api, ws.id, issue.id, previous?.id ?? "", true),
    enabled: Boolean(previous),
    retry: false,
  });
  const previousComments = previousDiff.data?.lineComments ?? previous?.lineComments ?? [];
  const [expanded, setExpanded] = useState<ReadonlySet<string>>(new Set());
  const squads = useQuery({
    ...squadsQueryOptions(api, ws.id, { includeArchived: true }),
    enabled: ws.role !== "guest" && rounds.some((round) => round.squadId),
  });
  const issueRuns = useInfiniteQuery({
    ...issueRunsInfiniteQueryOptions(api, ws.id, issue.id),
    enabled: rounds.some((round) => Boolean(round.runId)),
  });
  const runById = new Map<string, Run>();
  for (const page of issueRuns.data?.pages ?? []) {
    for (const run of page.runs) runById.set(run.id, run);
  }
  const roundEvidence = (round: Round) =>
    round.runId ? (runById.get(round.runId) ?? cache.getQueryData<Run>(workKeys.run(ws.id, round.runId)))?.evidence : undefined;
  const roundPrUrl = (round: Round) => {
    if (round.prUrl) return round.prUrl;
    if (!round.runId) return undefined;
    return runById.get(round.runId)?.prUrl ?? cache.getQueryData<Run>(workKeys.run(ws.id, round.runId))?.prUrl;
  };
  const category = statuses.find((status) => status.key === issue.statusKey)?.category;
  const cancelled = category === "closed" || issue.statusKey === "cancelled";
  const closed =
    category === "done" || cancelled || issue.statusKey === "done";
  const latestRound = rounds[0];
  const approvedMergeRound =
    history.isSuccess &&
    !pending &&
    !cancelled &&
    latestRound?.state === "approved" &&
    issue.statusKey === latestRound.nextStatusKey &&
    !latestRound.invalidatedAt &&
    !usesPR &&
    !latestRound.waitingForMerge &&
    !roundPrUrl(latestRound)
      ? latestRound
      : undefined;
  const showHistoryPatch = (r: Round) => r.automatic || !pending && rounds[0]?.id === r.id;
  const activeDiffRound = pending ?? approvedMergeRound;
  const activeDiff = useQuery({
    ...reviewDiffQueryOptions(api, ws.id, issue.id, activeDiffRound?.id ?? ""),
    enabled: Boolean(activeDiffRound),
    retry: false,
  });
  const pendingLineCommentCount = pending ? (activeDiff.data?.lineComments.length ?? 0) : 0;
  const [criteria, setCriteria] = useState<string>();
  const criteriaDirty = criteria !== undefined && criteria !== (issue.acceptanceCriteria ?? "");
  const [delivery, setDelivery] = useState<ReviewDeliveryInput>({});
  const [revisingRound, setRevisingRound] = useState<string>();
  const [target, setTarget] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const availableGates = gates.filter((gate) => {
    const latest = rounds.find((r) => r.workflowId === resolved.workflowId && r.statusKey === gate.statusKey);
    return latest?.state !== "approved" || !!latest.invalidatedAt;
  });
  const defaultGate = availableGates[0];
  const selectedGate = availableGates.find((gate) => gate.statusKey === target) ?? defaultGate;
  async function act(operation: () => Promise<unknown>) {
    if (busy) return;
    setBusy(true);
    setError("");
    try {
      await operation();
      await invalidateIssueReviewState(cache, ws.id, issue.id);
    } catch (cause) {
      setError(errorMessage(cause));
      void history.refetch();
    } finally {
      setBusy(false);
    }
  }
  if (!gates.length && !rounds.length) return null;
  return (
    <section className={embedded ? "grid gap-3 rounded-control bg-surface p-3" : "grid gap-3 rounded-panel border border-divider p-4"}
      aria-label={embedded ? undefined : t("reviewTitle")}>
      {!embedded && <h2 className="text-heading font-semibold">{t("reviewTitle")}</h2>}
      <LoadFeedback queries={[history]} />
      {error && (
        <Callout role="alert" tone="warning">
          {error}
        </Callout>
      )}
      {!!gates.length && !closed && (
        <div className="grid gap-2">
          <Field label={t("reviewTaskCriteria")}>
            {(p) => (
              <Textarea
                {...p}
                value={criteria ?? issue.acceptanceCriteria ?? ""}
                onChange={(e) => setCriteria(e.target.value)}
              />
            )}
          </Field>
          <Button
            className="justify-self-start"
            variant="secondary"
            size="sm"
            disabled={busy || !criteriaDirty}
            onClick={() =>
              void act(async () => {
                await api.updateIssue(issue.id, { acceptanceCriteria: criteria });
                setCriteria(undefined);
              })
            }
          >
            {t("reviewSaveCriteria")}
          </Button>
          {criteriaDirty && (
            <p className="text-caption text-warning-ink">{t("reviewCriteriaUnsavedHint")}</p>
          )}
        </div>
      )}
      {pending && (
        <div className="grid gap-3">
          <h3 className="font-medium">
            {t("reviewVersion", { round: pending.round })} · {t(processing ? "deliveryProcessing" : "reviewPending")}
          </h3>
          {pending.automatic && <p>{t(usesPR || roundPrUrl(pending) ? "deliveryPREffect" : "deliveryAdvanceEffect")}</p>}
          <RoundDetails round={pending} members={members} agents={agents} squads={squads.data?.squads} prUrl={roundPrUrl(pending)} evidence={roundEvidence(pending)} apiBase={effectiveApiBase} />
          <ReviewDiffPanel
            key={pending.id}
            issueId={issue.id}
            reviewId={pending.id}
            showLocalMerge={history.isSuccess && issue.statusKey === pending.statusKey && !usesPR && !roundPrUrl(pending)}
            canComment={Boolean(me.user.id)}
            isPendingReview
            currentUserId={me.user.id}
            canAdmin={canAdmin}
          />
          {previous && (Boolean(previous.reason) || previousComments.length > 0) && (
            <Callout tone="warning">
              <div className="grid gap-2">
                <p className="font-medium">{t("reviewPrior")}</p>
                {previous.reason && (
                  <Markdown source={previous.reason} slug={ws.slug} members={members} agents={agents} squads={squads.data?.squads} />
                )}
                {previousComments.length > 0 && <RoundLineComments comments={previousComments} />}
              </div>
            </Callout>
          )}
          {!closed && !processing && !pending.waitingForMerge && pending.statusKey === issue.statusKey &&
            ws.role !== "guest" && pending.submittedBy.type === "member" && pending.submittedBy.id === me.user.id && (
            revisingRound === pending.id ? <fieldset className="grid gap-2" disabled={busy}>
              <ReviewDeliveryFields issueId={issue.id} value={delivery} onChange={setDelivery} />
              <div className="flex flex-wrap gap-2">
                <Button variant={pending.reviewerId === me.user.id || (pending.automatic && canAdmin) ? "secondary" : "primary"}
                  disabled={criteriaDirty || (!delivery.reviewCommentId && !delivery.reviewSummary?.trim())}
                  onClick={() => void act(async () => {
                    await api.moveIssue(issue.id, { statusKey: pending.statusKey, beforeId: null, afterId: null, ...delivery });
                    setRevisingRound(undefined);
                    setDelivery({});
                  })}>{t("reviewResubmitDelivery")}</Button>
                <Button variant="ghost" onClick={() => { setRevisingRound(undefined); setDelivery({}); }}>{t("cancel")}</Button>
              </div>
            </fieldset> : <Button size="sm" variant="secondary" className="justify-self-start"
              onClick={() => {
                setDelivery(pending.commentId ? { reviewCommentId: pending.commentId } : { reviewSummary: pending.delivery });
                setRevisingRound(pending.id);
              }}>{t("reviewReviseDelivery")}</Button>
          )}
          <ReviewActions
            key={pending.id + pending.reviewerId}
            issue={issue}
            round={pending}
            steps={steps}
            statuses={statuses}
            members={members}
            busy={busy || processing}
            act={act}
            hasPR={Boolean(pending.automatic && (usesPR || roundPrUrl(pending)))}
            lineCommentCount={pendingLineCommentCount}
            evidence={roundEvidence(pending)}
          />
        </div>
      )}
      {!pending && !closed && selectedGate && history.isSuccess && (
        <fieldset disabled={busy} className="grid gap-2">
          {availableGates.length > 1 && (
            <Field label={t("reviewGate")}>
              {(p) => (
                <Select {...p} value={selectedGate.statusKey} onChange={(e) => setTarget(e.target.value)}>
                  {availableGates.map((g) => (
                    <option key={g.statusKey} value={g.statusKey}>
                      {resolveStatusLabel(statuses, g.statusKey)}
                    </option>
                  ))}
                </Select>
              )}
            </Field>
          )}
          <ReviewDeliveryFields issueId={issue.id} value={delivery} onChange={setDelivery} />
          <Button
            className="justify-self-start"
            disabled={
              (!delivery.reviewCommentId && !delivery.reviewSummary?.trim()) || criteriaDirty
            }
            onClick={() =>
              void act(async () => {
                await api.moveIssue(issue.id, {
                  statusKey: selectedGate.statusKey,
                  beforeId: null,
                  afterId: null,
                  ...delivery,
                });
                setDelivery({});
              })
            }
          >
            {t("reviewSubmit")}
          </Button>
        </fieldset>
      )}
      {approvedMergeRound && <LocalMergeCommand diff={activeDiff.data?.diff} />}
      {rounds
        .filter((r) => r.state !== "pending")
        .map((r) => (
          <details key={r.id} className="border-t border-divider pt-2" onToggle={event => {
            const open = event.currentTarget.open;
            setExpanded(current => {
              if (current.has(r.id) === open) return current;
              const next = new Set(current);
              if (open) next.add(r.id);
              else next.delete(r.id);
              return next;
            });
          }}>
            <summary className="cursor-pointer font-medium">
              {t("reviewVersion", { round: r.round })} · {t(r.waitingForMerge && issue.statusKey===r.statusKey && rounds[0]?.id===r.id ? "deliveryWaitingMerge" : stateLabels[r.state])}
              {r.invalidatedAt && ` · ${t("reviewInvalidated")}`}
            </summary>
            <RoundDetails round={r} expanded={expanded.has(r.id)} showPatch={showHistoryPatch(r)} members={members} agents={agents} squads={squads.data?.squads} prUrl={roundPrUrl(r)} evidence={roundEvidence(r)} apiBase={effectiveApiBase} />
            {expanded.has(r.id) && showHistoryPatch(r) && (
              <div className="mt-2">
                <ReviewDiffPanel
                  issueId={issue.id}
                  reviewId={r.id}
                  showLocalMerge={false}
                  canComment={false}
                  isPendingReview={false}
                  currentUserId={me.user.id}
                  canAdmin={canAdmin}
                />
              </div>
            )}
          </details>
        ))}
    </section>
  );
}
