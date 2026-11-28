"use client";

import {
  applicableSteps,
  issueReviewsQuery,
  paths,
  projectsQueryOptions,
  reviewKeys,
  squadsQueryOptions,
  workKeys,
  workPrefixes,
  workflowsQueryOptions,
  type Agent,
  type IssueDetail,
  type IssueReviews,
  type Member,
  type ReviewDecisionInput,
  type ReviewDeliveryInput,
  type Squad,
  type Status,
  type WorkflowStep,
} from "@baton/core";
import { Button, Callout, Field, Select, Textarea } from "@baton/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { errorMessage } from "../error-message";
import { format, t } from "../i18n";
import { useAuth } from "../layout/auth-guard";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { statusKeyLabel } from "../status-label";
import { memberName } from "./issue-display";
import { LoadFeedback } from "../settings/settings-controls";
import { ReviewDeliveryFields } from "./review-delivery-fields";

type Round = IssueReviews["reviews"][number];
const stateLabels = {
  pending: "reviewPending",
  approved: "reviewApproved",
  returned: "reviewReturned",
  cancelled: "reviewCancelled",
  unknown: "reviewUnknown",
} as const;

function RoundDetails({
  round,
  members,
  agents,
  squads,
}: {
  round: Round;
  members: readonly Member[];
  agents?: readonly Agent[];
  squads?: readonly Squad[];
}) {
  const { slug } = useWorkspace();
  const submitter =
    round.submittedBy.type === "member"
      ? memberName(round.submittedBy.id, members)
      : (agents?.find((a) => a.id === round.submittedBy.id)?.name ?? round.submittedBy.id);
  return (
    <div id={`review-${round.id}`} className="grid scroll-mt-4 gap-2">
      <p className="text-caption text-muted">
        {format(t("reviewPeople"), { submitter, reviewer: memberName(round.reviewerId, members) })}
      </p>
      {round.squadId && (
        <p className="text-caption">
          {t("reviewSquad")} ·{" "}
          <NavigationLink href={paths.squad(slug, round.squadId)}>
            {squads?.find((squad) => squad.id === round.squadId)?.name ?? round.squadId}
          </NavigationLink>
        </p>
      )}
      {[
        [t("reviewStepCriteria"), round.stepCriteria],
        [t("reviewFrozenCriteria"), round.issueCriteria],
        [t("reviewDelivery"), round.delivery],
        [t("reviewDecisionReason"), round.reason],
      ]
        .filter(([, text]) => text)
        .map(([label, text]) => (
          <div key={label}>
            <p className="text-caption font-medium text-muted">{label}</p>
            <p className="whitespace-pre-wrap wrap-anywhere">{text}</p>
          </div>
        ))}
      {round.commentId && (
        <a className="justify-self-start text-caption text-info-ink underline" href={`#comment-${round.commentId}`}>
          {format(t("reviewSource"), { version: round.commentRevision ?? 1 })}
        </a>
      )}
      {round.runId && <NavigationLink href={paths.run(slug, round.runId)}>{t("runDetail")}</NavigationLink>}
      {round.decidedBy && (
        <p className="text-caption">{format(t("reviewSigned"), { reviewer: memberName(round.decidedBy, members) })}</p>
      )}
    </div>
  );
}

function ReviewActions({
  round,
  steps,
  statuses,
  members,
  act,
  busy,
}: {
  round: Round;
  steps: readonly WorkflowStep[];
  statuses: readonly Status[];
  members: readonly Member[];
  busy: boolean;
  act: (operation: () => Promise<unknown>) => Promise<void>;
}) {
  const api = useApi();
  const { me } = useAuth();
  const { role } = useWorkspace();
  const [reason, setReason] = useState("");
  const [reviewer, setReviewer] = useState(round.reviewerId);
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
  const canSign = round.reviewerId === me.user.id;
  const eligibleReviewers = members.filter((member) =>
    member.userId === round.reviewerId || round.submittedBy.type !== "member" || member.userId !== round.submittedBy.id);
  function decide(state: ReviewDecisionInput["state"]) {
    return act(() =>
      api.decideIssueReview(round.issueId, round.id, {
        state,
        reason,
        backStatusKey: state === "returned" ? back : undefined,
      }),
    );
  }
  return (
    <fieldset disabled={busy} className="grid gap-3">
      <Field label={t("reviewReason")}>
        {(p) => <Textarea {...p} value={reason} onChange={(e) => setReason(e.target.value)} />}
      </Field>
      {canSign && !round.backStatusKey && (
        <Field label={t("reviewBack")}>
          {(p) => (
            <Select {...p} value={back} onChange={(e) => setBack(e.target.value)}>
              {earlier.map((s) => (
                <option key={s.statusKey} value={s.statusKey}>
                  {statusKeyLabel(s.statusKey)}
                </option>
              ))}
            </Select>
          )}
        </Field>
      )}
      <div className="flex flex-wrap gap-2">
        {canSign && (
          <>
            <Button onClick={() => void decide("approved")}>{t("reviewApprove")}</Button>
            <Button variant="secondary" disabled={!reason.trim() || !back} onClick={() => void decide("returned")}>
              {t("reviewReturn")}
            </Button>
          </>
        )}
        <Button variant="ghost" disabled={!reason.trim()} onClick={() => void decide("cancelled")}>
          {t("reviewCancel")}
        </Button>
      </div>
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
}: {
  issue: IssueDetail;
  statuses: readonly Status[];
  members: readonly Member[];
  agents?: readonly Agent[];
}) {
  const api = useApi();
  const ws = useWorkspace();
  const cache = useQueryClient();
  const projects = useQuery(projectsQueryOptions(api, ws.id));
  const workflows = useQuery(workflowsQueryOptions(api, ws.id));
  const project = projects.data?.projects.find((p) => p.id === issue.projectId);
  const steps = applicableSteps({ projectId: issue.projectId, project }, workflows.data?.workflows) ?? [];
  const gates = steps.filter((s) => s.requiresReview);
  const history = useQuery(issueReviewsQuery(api, ws.id, issue.id));
  const rounds = history.data?.reviews ?? [];
  const squads = useQuery({
    ...squadsQueryOptions(api, ws.id, { includeArchived: true }),
    enabled: rounds.some((round) => round.squadId),
  });
  const pending = rounds.find((r) => r.state === "pending");
  const category = statuses.find((status) => status.key === issue.statusKey)?.category;
  const closed =
    category === "done" || category === "closed" || issue.statusKey === "done" || issue.statusKey === "cancelled";
  const [criteria, setCriteria] = useState<string>();
  const [delivery, setDelivery] = useState<ReviewDeliveryInput>({});
  const [target, setTarget] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const availableGates = gates.filter((gate) => {
    const latest = rounds.find((r) => r.workflowId === project?.workflowId && r.statusKey === gate.statusKey);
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
      await Promise.all([
        cache.invalidateQueries({ queryKey: reviewKeys.all(ws.id) }),
        cache.invalidateQueries({ queryKey: workPrefixes.issue(ws.id) }),
        cache.invalidateQueries({ queryKey: workPrefixes.issues(ws.id) }),
        cache.invalidateQueries({ queryKey: workKeys.activities(ws.id, issue.id) }),
      ]);
    } catch (cause) {
      setError(errorMessage(cause));
      void history.refetch();
    } finally {
      setBusy(false);
    }
  }
  if (!gates.length && !rounds.length) return null;
  return (
    <section className="grid gap-3 rounded-panel border border-divider p-4" aria-label={t("reviewTitle")}>
      <h2 className="text-heading font-semibold">{t("reviewTitle")}</h2>
      <LoadFeedback queries={[history]} />
      {error && (
        <Callout role="alert" tone="warning">
          {error}
        </Callout>
      )}
      {!!gates.length && !closed && (
        <div className="grid justify-items-start gap-2">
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
            variant="secondary"
            size="sm"
            disabled={busy || criteria === undefined || criteria === (issue.acceptanceCriteria ?? "")}
            onClick={() =>
              void act(async () => {
                await api.updateIssue(issue.id, { acceptanceCriteria: criteria });
                setCriteria(undefined);
              })
            }
          >
            {t("reviewSaveCriteria")}
          </Button>
        </div>
      )}
      {pending && (
        <div className="grid gap-3">
          <h3 className="font-medium">
            {format(t("reviewVersion"), { round: pending.round })} · {t("reviewPending")}
          </h3>
          <RoundDetails round={pending} members={members} agents={agents} squads={squads.data?.squads} />
          {rounds[1]?.state === "returned" && (
            <Callout tone="warning">
              {t("reviewPrior")} · {rounds[1].reason}
            </Callout>
          )}
          <ReviewActions
            key={pending.id + pending.reviewerId}
            round={pending}
            steps={steps}
            statuses={statuses}
            members={members}
            busy={busy}
            act={act}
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
                      {statusKeyLabel(g.statusKey)}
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
              (!delivery.reviewCommentId && !delivery.reviewSummary?.trim()) || (criteria !== undefined && criteria !== (issue.acceptanceCriteria ?? ""))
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
      {rounds
        .filter((r) => r.state !== "pending")
        .map((r) => (
          <details key={r.id} className="border-t border-divider pt-2">
            <summary className="cursor-pointer font-medium">
              {format(t("reviewVersion"), { round: r.round })} · {t(stateLabels[r.state])}
              {r.invalidatedAt && ` · ${t("reviewInvalidated")}`}
            </summary>
            <RoundDetails round={r} members={members} agents={agents} squads={squads.data?.squads} />
          </details>
        ))}
    </section>
  );
}
