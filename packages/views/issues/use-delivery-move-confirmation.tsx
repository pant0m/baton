import { ApiError, invalidateIssueReviewState, type IssueReview, type WorkflowStep } from "@baton/core";
import { Button, ConfirmDialog, Field, Textarea } from "@baton/ui";
import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useAuth } from "../platform/auth-context";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";

type MoveDecision = { round: IssueReview; forward: boolean; back: string };

export function useDeliveryMoveConfirmation(
  onError: (message?: string) => void,
  onSigned?: () => void,
) {
  const api = useApi();
  const client = useQueryClient();
  const { id, role } = useWorkspace();
  const { me } = useAuth();
  const [decision, setDecision] = useState<MoveDecision>();
  const [reason, setReason] = useState("");
  const [error, setError] = useState<unknown>();
  const [signing, setSigning] = useState(false);

  async function check(issueId: string, target: string, steps?: readonly WorkflowStep[] | null) {
    try {
      const history = await api.listIssueReviews(issueId);
      const round = history.reviews.find(r => r.automatic && r.state === "pending");
      if (!round) return false;
      if (round.reviewerId !== me.user.id && role !== "admin" && role !== "owner") {
        onError(t("reviewRequiredError"));
        return true;
      }
      const from = steps?.find(step => step.statusKey === round.statusKey);
      const to = steps?.find(step => step.statusKey === target);
      const forward = from && to ? to.position > from.position : target === round.nextStatusKey;
      onError(undefined);
      setError(undefined);
      setReason("");
      setDecision({ round, forward, back: round.backStatusKey ?? target });
      return true;
    } catch (cause) {
      onError(errorMessage(cause));
      return true;
    }
  }

  function checkMove(issue: { id: string; statusKey: string }, target: string, steps?: readonly WorkflowStep[] | null) {
    const step = steps?.find(s => s.statusKey === issue.statusKey);
    if (issue.statusKey === "in_review" && target !== issue.statusKey && !step?.requiresReview && (!step || step.handler.type === "none")) {
      return check(issue.id, target, steps);
    }
  }

  async function sign(approveOnly?: boolean) {
    if (!decision || signing) return;
    const { round, forward, back } = decision;
    setSigning(true);
    setError(undefined);
    try {
      await api.decideIssueReview(round.issueId, round.id, {
        state: forward ? "approved" : "returned", reason, approveOnly,
        backStatusKey: forward ? undefined : back,
      });
      await invalidateIssueReviewState(client, id, round.issueId);
      setDecision(undefined);
      onSigned?.();
    } catch (cause) {
      setError(cause);
    } finally {
      setSigning(false);
    }
  }

  const canApproveOnly = decision?.forward && error instanceof ApiError &&
    ["runtime_offline", "rpc_timeout", "pr_ready_failed"].includes(error.code);
  const dialog = decision && (
    <ConfirmDialog title={t(decision.forward ? "reviewApprove" : "reviewReturn")} cancelLabel={t("cancel")}
      pending={signing} confirmDisabled={!decision.forward && !reason.trim()} error={error ? errorMessage(error) : undefined}
      onClose={() => setDecision(undefined)} onConfirm={() => void sign()}>
      <p>{t("reviewVersion", { round: decision.round.round })} · {decision.round.delivery}</p>
      {!decision.forward && <Field label={t("reviewReason")}>
        {props => <Textarea {...props} value={reason} onChange={event => setReason(event.target.value)} />}
      </Field>}
      {canApproveOnly && <Button variant="secondary" disabled={signing} onClick={() => void sign(true)}>
        {t("deliveryApproveOnly")}
      </Button>}
    </ConfirmDialog>
  );
  return { checkMove, dialog };
}
