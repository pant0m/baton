import { ConfirmDialog } from "@baton/ui";
import type { ReviewDeliveryInput } from "@baton/core";
import { useState } from "react";
import { format, t } from "../i18n";
import { formatSquads } from "../i18n/zh-squads";
import { ReviewDeliveryFields } from "./review-delivery-fields";

export function ReviewDeliveryConfirm({ issueId, explanation, pending = false, error, onClose, onConfirm }: {
  issueId: string;
  explanation: string;
  pending?: boolean;
  error?: string;
  onClose: () => void;
  onConfirm: (delivery: ReviewDeliveryInput) => void;
}) {
  const [delivery, setDelivery] = useState<ReviewDeliveryInput>({});
  return <ConfirmDialog title={t("reviewSubmit")} cancelLabel={t("cancel")} pending={pending} error={error}
    confirmDisabled={!delivery.reviewCommentId && !delivery.reviewSummary?.trim()}
    onClose={onClose} onConfirm={() => onConfirm(delivery)}>
    <p className="text-muted">{explanation}</p>
    <fieldset disabled={pending} className="grid gap-3">
      <ReviewDeliveryFields issueId={issueId} value={delivery} onChange={setDelivery} />
    </fieldset>
  </ConfirmDialog>;
}

export function HandoffConfirm({ member, status, handlerType = "member", reviewIssueId, onClose, onConfirm }: {
  member: string;
  status: string;
  handlerType?: "member" | "agent" | "squad";
  reviewIssueId?: string;
  onClose: () => void;
  onConfirm: (delivery?: ReviewDeliveryInput) => void;
}) {
  const explanation = handlerType === "squad"
    ? formatSquads("issueHandoffSquadMove", { squad: member, status })
    : format(t("issueHandoffMove"), { member, status });
  if (reviewIssueId) return <ReviewDeliveryConfirm issueId={reviewIssueId} explanation={explanation}
    onClose={onClose} onConfirm={onConfirm} />;
  return <ConfirmDialog title={t("issueConfirmMove")} cancelLabel={t("cancel")} pending={false}
    onClose={onClose} onConfirm={() => onConfirm()}>
    <p className="text-muted">{explanation}</p>
  </ConfirmDialog>;
}
