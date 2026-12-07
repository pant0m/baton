import { AgentWorkloadSchema } from "@baton/core";
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { activateLanguage, t } from "../i18n";
import { WorkspaceGuard } from "../platform/workspace-guard";
import { AuthGuard } from "./auth-guard";
import { AgentLastRunSummary } from "./agent-workload";
import { RunEvidenceBadge, runEvidenceReviewNote } from "./run-evidence";
import { runFailureMessage } from "./run-failure-message";
import { setup, workspace } from "../test-support";

afterEach(async () => {
  await activateLanguage("zh-CN");
  cleanup();
});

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

test("localizes the evidence gate and repeated failure messages in run cards and sidebar status cards", async () => {
  const missingMsg = "run failed (code changed but no check command (the project's or the issue's) checked it)";
  const repeatedMsg = "run failed (the same verification failure happened twice)";

  expect(runFailureMessage(missingMsg)).toBe(t("runFailedVerificationMissing"));
  expect(t("runFailedVerificationMissing")).toContain("检查命令（项目的或任务的）");
  expect(runFailureMessage(repeatedMsg)).toBe(t("runFailedVerificationRepeated"));

  const mountSummary = (failureMessage: string) => setup(
    <AuthGuard><WorkspaceGuard slug={workspace.slug}>
      <AgentLastRunSummary workload={AgentWorkloadSchema.parse({
        agent_id: "agent-1", online: true, running: 0, queued: 0,
        last_run_id: "run-1", last_run_status: "failed", last_run_failure_kind: "permanent", last_run_failure_message: failureMessage,
      })} />
    </WorkspaceGuard></AuthGuard>,
  );

  let view = mountSummary(repeatedMsg);
  expect(await screen.findByText("最近失败：同样的检查失败连续出现了两次")).toBeTruthy();
  view.unmount();

  view = mountSummary(missingMsg);
  expect(await screen.findByText("最近失败：改了代码，但没有检查命令（项目的或任务的）验证这次改动")).toBeTruthy();
  view.unmount();

  await activateLanguage("en");
  expect(runFailureMessage(missingMsg)).toContain("check command (the project's or the issue's)");
  view = mountSummary(repeatedMsg);
  expect(await screen.findByText("Last failure: The same verification failure happened twice")).toBeTruthy();
  view.unmount();

  view = mountSummary(missingMsg);
  expect(await screen.findByText("Last failure: Code changed, but no check command (the project's or the issue's) checked it")).toBeTruthy();
  view.unmount();
});
