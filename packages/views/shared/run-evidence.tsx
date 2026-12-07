import type { RunEvidence, RunEvidenceLevel } from "@baton/core";
import { Badge, type BadgeTone } from "@baton/ui";
import { t } from "../i18n";

// Weak evidence is a reminder for the reviewer, not a failure, so it stays neutral.
const evidenceTones: Record<RunEvidenceLevel, BadgeTone> = {
  checked: "success", self_reported: "neutral", no_change: "neutral", check_failed: "danger",
};

export function runEvidenceLabel(evidence: RunEvidence) {
  switch (evidence.level) {
    case "checked": return t("runEvidenceChecked", { count: evidence.checks });
    case "self_reported": return t("runEvidenceSelfReported");
    case "no_change": return t("runEvidenceNoChange");
    case "check_failed": return t("runEvidenceCheckFailed");
  }
}

export function RunEvidenceBadge({ evidence, className = "" }: {
  evidence: RunEvidence | null | undefined;
  className?: string;
}) {
  if (!evidence) return null;
  return <Badge tone={evidenceTones[evidence.level]} className={className}>{runEvidenceLabel(evidence)}</Badge>;
}

export function runEvidenceReviewNote(evidence: RunEvidence | null | undefined) {
  if (evidence?.level === "self_reported") return t("runEvidenceReviewSelfReported");
  if (evidence?.level === "no_change") return t("runEvidenceReviewNoChange");
  return null;
}
