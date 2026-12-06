import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { t } from "../i18n";
import { RunEvidenceBadge, runEvidenceReviewNote } from "./run-evidence";
import { runFailureMessage } from "./run-failure-message";

afterEach(cleanup);

test.each([
  [{ level: "checked", checks: 3 }, t("runEvidenceChecked", { count: 3 })],
  [{ level: "self_reported", checks: 0 }, t("runEvidenceSelfReported")],
  [{ level: "no_change", checks: 0 }, t("runEvidenceNoChange")],
  [{ level: "check_failed", checks: 0 }, t("runEvidenceCheckFailed")],
] as const)("labels the %o evidence level", (evidence, label) => {
  render(<RunEvidenceBadge evidence={evidence} />);
  expect(screen.getByText(label)).toBeTruthy();
});

test("renders nothing for runs without a level", () => {
  const { container } = render(<RunEvidenceBadge evidence={null} />);
  expect(container.textContent).toBe("");
});

test("reviewers are told when the delivery rests on the agent's word or has no output", () => {
  expect(runEvidenceReviewNote({ level: "self_reported", checks: 0 })).toBe(t("runEvidenceReviewSelfReported"));
  expect(runEvidenceReviewNote({ level: "no_change", checks: 0 })).toBe(t("runEvidenceReviewNoChange"));
  expect(runEvidenceReviewNote({ level: "checked", checks: 1 })).toBeNull();
  expect(runEvidenceReviewNote(null)).toBeNull();
});

test("localizes the evidence gate and repeated failure messages", () => {
  expect(runFailureMessage("run failed (code changed but no project verification command checked it)")).toBe(t("runFailedVerificationMissing"));
  expect(runFailureMessage("run failed (the same verification failure happened twice)")).toBe(t("runFailedVerificationRepeated"));
});
