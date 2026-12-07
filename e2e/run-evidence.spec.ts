import { expect, test, type Page } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { workspace, write } from "./support/work";

async function created<T>(page: Page, method: "POST" | "PUT" | "PATCH", path: string, workspaceId: string, data: object, status = 201) {
  const response = await write(page, method, path, workspaceId, data);
  expect(response.status(), path).toBe(status);
  return await response.json() as T;
}

test("the reviewer sees that a delivery rests on the agent's word only", async ({ page }) => {
  test.setTimeout(60_000);
  const ws = await workspace(page);
  const headers = { "X-Workspace-ID": ws.id };
  const me = await (await page.request.get("/api/me")).json() as { user: { id: string } };

  const issue = await test.step("Set up a reviewed project and an agent run on an isolated worktree", async () => {
    const flow = await created<{ id: string }>(page, "POST", "/api/workflows", ws.id, {
      name: "Reviewed delivery",
      steps: [
        { status_key: "todo" }, { status_key: "in_progress" },
        { status_key: "in_review", handler: { type: "member", id: me.user.id }, requires_review: true,
          next_status_key: "done", back_status_key: "in_progress" },
        { status_key: "done" }, { status_key: "cancelled" },
      ],
    });
    const project = await created<{ id: string }>(page, "POST", "/api/projects", ws.id, { name: "Evidence" });
    await created(page, "PUT", `/api/projects/${project.id}/workflow`, ws.id, { workflow_id: flow.id }, 200);
    const { token } = await created<{ token: string }>(page, "POST", "/api/tokens", ws.id, { name: "evidence-runtime" });
    const daemonHeaders = { ...headers, Authorization: `Bearer ${token}` };
    const register = await page.request.post("/api/daemon/register", {
      headers: daemonHeaders,
      data: {
        machine_id: "evidence-test", machine_name: "Test", boot_id: crypto.randomUUID(),
        daemon_secret: crypto.randomUUID(), runtimes: [{ cli_kind: "codex", cli_version: "1", max_concurrency: 1 }],
      },
    });
    expect(register.status()).toBe(200);
    const { runtimes: [runtime] } = await register.json() as { runtimes: { id: string; generation: number }[] };
    if (!runtime) throw new Error("Test runtime missing from registration");
    const agent = await created<{ id: string }>(page, "POST", "/api/agents", ws.id, { name: "Builder", runtime_id: runtime.id });
    const issue = await created<{ id: string; identifier: string }>(page, "POST", "/api/issues", ws.id, {
      title: "Ship the parser fix", project_id: project.id, status_key: "in_progress",
      assignee: { type: "agent", id: agent.id },
    });

    const daemon = { runtime_id: runtime.id, generation: runtime.generation };
    const claim = await page.request.post("/api/daemon/runs/claim", { headers: daemonHeaders, data: daemon });
    expect(claim.status()).toBe(200);
    const { run, run_token: runToken } = await claim.json() as { run: { id: string }; run_token: string };
    const start = await page.request.post(`/api/daemon/runs/${run.id}/start`, {
      headers: daemonHeaders, data: { ...daemon, context_ack: { workspace_strategy: "repo_worktree", staged_skill_count: 0 } },
    });
    expect(start.ok()).toBe(true);

    const runHeaders = { ...headers, Authorization: `Bearer ${runToken}` };
    const comment = await page.request.post(`/api/issues/${issue.id}/comments`, { headers: runHeaders, data: { body: "Parser fixed." } });
    expect(comment.status()).toBe(201);
    const { comment: delivery } = await comment.json() as { comment: { id: string } };
    const submitted = await page.request.post(`/api/issues/${issue.id}/move`, {
      headers: runHeaders, data: { status_key: "in_review", review_comment_id: delivery.id },
    });
    expect(submitted.ok()).toBe(true);
    const finished = await page.request.post(`/api/daemon/runs/${run.id}/finish`, {
      headers: daemonHeaders, data: { ...daemon, outcome: "completed", final_text: "Parser fixed." },
    });
    expect(finished.ok()).toBe(true);

    const detail = await page.request.get(`/api/runs/${run.id}`, { headers });
    expect(await detail.json()).toMatchObject({ evidence: "self_reported", evidence_checks: 0 });
    return issue;
  });

  await test.step("The review card shows the evidence and keeps English review buttons on one line", async () => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto(`/${ws.slug}/issues/${issue.identifier}`);
    const review = page.getByRole("region", { name: t("reviewTitle") });
    await review.getByRole("button", { name: t("reviewTitle") }).click();
    await expect(review.getByText(t("runEvidenceSelfReported"), { exact: true })).toBeVisible();
    await expect(review.getByRole("button", { name: t("reviewApprove"), exact: true })).toBeVisible();
    await expect(review.getByText(t("runEvidenceReviewSelfReported"), { exact: true })).toBeVisible();

    await created(page, "PATCH", "/api/me", ws.id, { interface_language: "en" }, 200);
    await page.reload();
    const enReview = page.getByRole("region", { name: "Delivery and review" });
    await enReview.getByRole("button", { name: "Delivery and review" }).click();
    const approveBtn = enReview.getByRole("button", { name: "Approve and hand off", exact: true });
    const requestChangesBtn = enReview.getByRole("button", { name: "Request changes", exact: true });
    const cancelBtn = enReview.getByRole("button", { name: "Cancel issue", exact: true });
    const note = enReview.getByText("No machine check ran on this delivery. Check the changes yourself before approving.", { exact: true });
    await expect(approveBtn).toBeVisible();
    await expect(note).toBeVisible();
    const [approveBox, returnBox, cancelBox, noteBox] = await Promise.all([
      approveBtn.boundingBox(), requestChangesBtn.boundingBox(), cancelBtn.boundingBox(), note.boundingBox(),
    ]);
    expect(approveBox && returnBox && cancelBox && noteBox).toBeTruthy();
    expect(Math.abs(approveBox!.y - returnBox!.y)).toBeLessThan(4);
    expect(Math.abs(approveBox!.y - cancelBox!.y)).toBeLessThan(4);
    expect(noteBox!.y).toBeGreaterThanOrEqual(approveBox!.y + approveBox!.height - 1);
    await created(page, "PATCH", "/api/me", ws.id, { interface_language: "zh-CN" }, 200);
  });
});

test("retried run receipt shows the previous check failure and 390px run comparison keeps evidence badges inside the viewport", async ({ page }) => {
  test.setTimeout(60_000);
  const ws = await workspace(page);
  const headers = { "X-Workspace-ID": ws.id };
  const { token } = await created<{ token: string }>(page, "POST", "/api/tokens", ws.id, { name: "evidence-compare-rt" });
  const daemonHeaders = { ...headers, Authorization: `Bearer ${token}` };
  const register = await page.request.post("/api/daemon/register", {
    headers: daemonHeaders,
    data: {
      machine_id: "evidence-compare", machine_name: "CompareTest", boot_id: crypto.randomUUID(),
      daemon_secret: crypto.randomUUID(), runtimes: [{ cli_kind: "codex", cli_version: "1", max_concurrency: 1 }],
    },
  });
  expect(register.status()).toBe(200);
  const { runtimes: [runtime] } = await register.json() as { runtimes: { id: string; generation: number }[] };
  if (!runtime) throw new Error("Test runtime missing");
  const agent = await created<{ id: string }>(page, "POST", "/api/agents", ws.id, { name: "Codex Runner", runtime_id: runtime.id });
  await created(page, "POST", "/api/issues", ws.id, {
    title: "Fix compile failure", status_key: "in_progress", assignee: { type: "agent", id: agent.id },
  });
  const daemon = { runtime_id: runtime.id, generation: runtime.generation };

  const claim1 = await page.request.post("/api/daemon/runs/claim", { headers: daemonHeaders, data: daemon });
  expect(claim1.status()).toBe(200);
  const { run: run1 } = await claim1.json() as { run: { id: string } };
  await page.request.post(`/api/daemon/runs/${run1.id}/start`, {
    headers: daemonHeaders, data: { ...daemon, context_ack: { workspace_strategy: "repo_worktree", staged_skill_count: 0 } },
  });
  const finish1 = await page.request.post(`/api/daemon/runs/${run1.id}/finish`, {
    headers: daemonHeaders,
    data: {
      ...daemon, outcome: "failed", failure_kind: "permanent", failure_code: "verification_repeated",
      verification: [
        { name: "compile-gate", passed: false, exit_code: 2, attempt: 1, output_snippet: "main.go:12: undefined: MissingSymbol", source: "issue" },
        { name: "compile-gate", passed: false, exit_code: 2, attempt: 2, output_snippet: "main.go:12: undefined: MissingSymbol", source: "issue" },
      ],
      changed_files: ["main.go"],
    },
  });
  expect(finish1.ok()).toBe(true);

  const retry = await created<{ id: string }>(page, "POST", `/api/runs/${run1.id}/retry`, ws.id, {}, 201);
  const claim2 = await page.request.post("/api/daemon/runs/claim", { headers: daemonHeaders, data: daemon });
  expect(claim2.status()).toBe(200);
  const { run: run2 } = await claim2.json() as { run: { id: string } };
  expect(run2.id).toBe(retry.id);
  await page.request.post(`/api/daemon/runs/${run2.id}/start`, {
    headers: daemonHeaders, data: { ...daemon, context_ack: { workspace_strategy: "repo_worktree", staged_skill_count: 0 } },
  });
  const diff2 = await page.request.put(`/api/daemon/runs/${run2.id}/diff`, {
    headers: daemonHeaders,
    data: {
      ...daemon,
      files: [{ path: "main.go", status: "M", additions: 2, deletions: 0 }],
      total_additions: 2,
      total_deletions: 0,
    },
  });
  expect(diff2.ok()).toBe(true);
  const finish2 = await page.request.post(`/api/daemon/runs/${run2.id}/finish`, {
    headers: daemonHeaders,
    data: {
      ...daemon, outcome: "completed", final_text: "Fixed MissingSymbol.",
      verification: [
        { name: "compile-gate", passed: true, exit_code: 0, attempt: 1, source: "issue" },
        { name: "lint", passed: true, exit_code: 0, attempt: 1 },
      ],
    },
  });
  expect(finish2.ok()).toBe(true);

  await page.setViewportSize({ width: 1280, height: 900 });
  await page.goto(`/${ws.slug}/runs/${run2.id}`);
  const prevSection = page.getByRole("region", { name: t("runContextPreviousFailure") });
  await expect(prevSection).toBeVisible();
  await expect(prevSection.getByText(t("runContextPreviousFailureRepeated"))).toBeVisible();
  await expect(prevSection.getByText("compile-gate")).toBeVisible();
  await expect(prevSection.getByText(t("runContextPreviousFailureExitCode", { code: "2" }))).toBeVisible();
  await expect(prevSection.getByText("main.go", { exact: true })).toBeVisible();
  await expect(prevSection.locator("details")).not.toHaveAttribute("open", "");

  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(`/${ws.slug}/runs/compare?left=${run1.id}&right=${run2.id}`);
  const compareTable = page.getByRole("table", { name: t("runCompareTitle") });
  const failedBadge = compareTable.getByText(t("runEvidenceCheckFailed"), { exact: true });
  const checkedBadge = compareTable.getByText(t("runEvidenceChecked", { count: 2 }), { exact: true });
  await expect(failedBadge).toBeVisible();
  await expect(checkedBadge).toBeVisible();
  const [failedBox, checkedBox] = await Promise.all([failedBadge.boundingBox(), checkedBadge.boundingBox()]);
  expect(failedBox && checkedBox).toBeTruthy();
  expect(failedBox!.x).toBeGreaterThanOrEqual(0);
  expect(failedBox!.x + failedBox!.width).toBeLessThanOrEqual(390);
  expect(checkedBox!.x).toBeGreaterThanOrEqual(0);
  expect(checkedBox!.x + checkedBox!.width).toBeLessThanOrEqual(390);
});
