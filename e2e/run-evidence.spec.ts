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

  await test.step("The review card shows the evidence and a note beside Approve", async () => {
    await page.goto(`/${ws.slug}/issues/${issue.identifier}`);
    const review = page.getByRole("region", { name: t("reviewTitle") });
    await review.getByRole("button", { name: t("reviewTitle") }).click();
    await expect(review.getByText(t("runEvidenceSelfReported"), { exact: true })).toBeVisible();
    await expect(review.getByRole("button", { name: t("reviewApprove"), exact: true })).toBeVisible();
    await expect(review.getByText(t("runEvidenceReviewSelfReported"), { exact: true })).toBeVisible();
  });
});
