import { expect, test, type Page } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { webUrl } from "./support/ports";
import { column, workspace, write } from "./support/work";

async function created<T>(page: Page, method: "POST" | "PUT" | "PATCH", path: string, workspaceId: string, data: object, status = 201) {
  const response = await write(page, method, path, workspaceId, data);
  expect(response.status(), path).toBe(status);
  return await response.json() as T;
}

test.use({ viewport: { width: 1440, height: 900 } });

test("self-completed issues show in insights and filters, and the workspace closing setting redirects unverified agent closes to review", async ({ page, context }) => {
  test.setTimeout(90_000);
  await context.route(url => url.origin !== webUrl, route => route.abort());
  const ws = await workspace(page);
  const headers = { "X-Workspace-ID": ws.id };
  const me = await (await page.request.get("/api/me")).json() as { user: { id: string } };

  const { project, agent, daemonHeaders, daemon, selfIssue, gatedIssue } = await test.step("Create agent-authored issues and let the agent self-complete one under default allowed", async () => {
    const project = await created<{ id: string }>(page, "POST", "/api/projects", ws.id, { name: "Closing Gate" });
    await created(page, "POST", "/api/issues", ws.id, {
      title: "Member closed task", project_id: project.id, status_key: "done",
    });

    const { token } = await created<{ token: string }>(page, "POST", "/api/tokens", ws.id, { name: "closing-gate-runtime" });
    const daemonHeaders = { ...headers, Authorization: `Bearer ${token}` };
    const register = await page.request.post("/api/daemon/register", {
      headers: daemonHeaders,
      data: {
        machine_id: "closing-gate-test", machine_name: "Test", boot_id: crypto.randomUUID(),
        daemon_secret: crypto.randomUUID(), runtimes: [{ cli_kind: "codex", cli_version: "1", max_concurrency: 1 }],
      },
    });
    expect(register.status()).toBe(200);
    const { runtimes: [runtime] } = await register.json() as { runtimes: { id: string; generation: number }[] };
    if (!runtime) throw new Error("Test runtime missing from registration");
    const daemon = { runtime_id: runtime.id, generation: runtime.generation };
    const agent = await created<{ id: string }>(page, "POST", "/api/agents", ws.id, { name: "Builder", runtime_id: runtime.id });

    // Seed run so the agent run token can create unowned top-level issues.
    await created<{ id: string }>(page, "POST", "/api/issues", ws.id, {
      title: "Seed backlog triage", status_key: "in_progress", assignee: { type: "agent", id: agent.id },
    });
    const seedClaim = await page.request.post("/api/daemon/runs/claim", { headers: daemonHeaders, data: daemon });
    expect(seedClaim.status()).toBe(200);
    const { run: seedRun, run_token: seedToken } = await seedClaim.json() as { run: { id: string }; run_token: string };
    expect((await page.request.post(`/api/daemon/runs/${seedRun.id}/start`, {
      headers: daemonHeaders, data: { ...daemon, context_ack: { workspace_strategy: "repo_worktree", staged_skill_count: 0 } },
    })).ok()).toBe(true);
    const seedHeaders = { ...headers, Authorization: `Bearer ${seedToken}` };

    const selfRes = await page.request.post("/api/issues", {
      headers: seedHeaders, data: { title: "Agent closed task", status_key: "backlog" },
    });
    expect(selfRes.status()).toBe(201);
    const selfIssue = await selfRes.json() as { id: string; identifier: string };

    const gatedRes = await page.request.post("/api/issues", {
      headers: seedHeaders, data: { title: "Needs check before closing", status_key: "backlog" },
    });
    expect(gatedRes.status()).toBe(201);
    const gatedIssue = await gatedRes.json() as { id: string; identifier: string };

    expect((await page.request.post(`/api/daemon/runs/${seedRun.id}/finish`, {
      headers: daemonHeaders, data: { ...daemon, outcome: "completed", final_text: "Filed follow-ups." },
    })).ok()).toBe(true);

    // Assign and run the first agent-authored issue with no owner under default "allowed".
    await created(page, "PATCH", `/api/issues/${selfIssue.id}`, ws.id, { project_id: project.id, owner_id: null }, 200);
    await created(page, "PATCH", `/api/issues/${selfIssue.id}`, ws.id, {
      assignee: { type: "agent", id: agent.id }, status_key: "in_progress",
    }, 200);
    const claim1 = await page.request.post("/api/daemon/runs/claim", { headers: daemonHeaders, data: daemon });
    expect(claim1.status()).toBe(200);
    const { run: run1, run_token: runToken1 } = await claim1.json() as { run: { id: string }; run_token: string };
    expect((await page.request.post(`/api/daemon/runs/${run1.id}/start`, {
      headers: daemonHeaders, data: { ...daemon, context_ack: { workspace_strategy: "repo_worktree", staged_skill_count: 0 } },
    })).ok()).toBe(true);
    const moved1 = await page.request.post(`/api/issues/${selfIssue.id}/move`, {
      headers: { ...headers, Authorization: `Bearer ${runToken1}` }, data: { status_key: "done" },
    });
    expect(moved1.status()).toBe(200);
    expect(await moved1.json()).toMatchObject({
      status_key: "done",
      self_completed: true,
    });
    expect((await page.request.post(`/api/daemon/runs/${run1.id}/finish`, {
      headers: daemonHeaders, data: { ...daemon, outcome: "completed", final_text: "Closed under allowed." },
    })).ok()).toBe(true);

    return { project, agent, daemonHeaders, daemon, selfIssue, gatedIssue };
  });

  await test.step("Issue page, project insights, and task filter surface the self-completed mark", async () => {
    await page.goto(`/${ws.slug}/issues/${selfIssue.identifier}`);
    await expect(page.getByText(t("issueSelfCompletedBadge"), { exact: true }).first()).toBeVisible();

    await page.goto(`/${ws.slug}/projects/${project.id}`);
    const details = page.getByRole("complementary", { name: t("projectDetails") });
    const selfCompletedButton = details.getByRole("button", { name: `${t("projectSelfCompletedCount")} 1`, exact: true });
    await expect(selfCompletedButton).toBeVisible();
    await selfCompletedButton.click();

    await expect(page.getByRole("button", { name: t("issueFilterPillRemove", { label: t("issueSelfCompletedOnly") }) })).toBeVisible();
    const doneColumn = column(page, t("statusDone"));
    await expect(doneColumn.getByRole("link", { name: /Agent closed task/u })).toBeVisible();
    await expect(doneColumn.getByRole("link", { name: /Member closed task/u })).toHaveCount(0);
  });

  await test.step("Administrator changes the workspace setting to checked and an unverified agent close redirects to review", async () => {
    await page.goto(`/${ws.slug}/settings/general`);
    const select = page.getByLabel(t("generalAgentCompletionTitle"), { exact: true });
    await expect(select).toHaveValue("allowed");
    const saved = page.waitForResponse(
      res => new URL(res.url()).pathname === "/api/workspace" && res.request().method() === "PATCH",
    );
    await select.selectOption("checked");
    expect((await saved).status()).toBe(200);
    await page.reload();
    await expect(page.getByLabel(t("generalAgentCompletionTitle"), { exact: true })).toHaveValue("checked");

    await created(page, "PATCH", `/api/issues/${gatedIssue.id}`, ws.id, { project_id: project.id, owner_id: null }, 200);
    await created(page, "PATCH", `/api/issues/${gatedIssue.id}`, ws.id, {
      assignee: { type: "agent", id: agent.id }, status_key: "in_progress",
    }, 200);
    const claim2 = await page.request.post("/api/daemon/runs/claim", { headers: daemonHeaders, data: daemon });
    expect(claim2.status()).toBe(200);
    const { run: run2, run_token: runToken2 } = await claim2.json() as { run: { id: string }; run_token: string };
    expect((await page.request.post(`/api/daemon/runs/${run2.id}/start`, {
      headers: daemonHeaders, data: { ...daemon, context_ack: { workspace_strategy: "repo_worktree", staged_skill_count: 0 } },
    })).ok()).toBe(true);
    const runHeaders2 = { ...headers, Authorization: `Bearer ${runToken2}` };
    const commentRes = await page.request.post(`/api/issues/${gatedIssue.id}/comments`, {
      headers: runHeaders2, data: { body: "Ready for review without automated checks." },
    });
    expect(commentRes.status()).toBe(201);

    const moved2 = await page.request.post(`/api/issues/${gatedIssue.id}/move`, {
      headers: runHeaders2, data: { status_key: "done" },
    });
    expect(moved2.status()).toBe(200);
    const moved2Body = await moved2.json() as Record<string, unknown>;
    expect(moved2Body).toMatchObject({
      status_key: "in_review",
      assignee: { type: "member", id: me.user.id },
      completion_review: {
        rule: "checked",
        requested_status_key: "done",
        status_key: "in_review",
        reviewer: { id: me.user.id },
        delivery_submitted: true,
      },
    });
    expect(Boolean(moved2Body.self_completed)).toBe(false);
    expect((await page.request.post(`/api/daemon/runs/${run2.id}/finish`, {
      headers: daemonHeaders, data: { ...daemon, outcome: "completed", final_text: "Sent to review." },
    })).ok()).toBe(true);

    await page.goto(`/${ws.slug}/issues/${gatedIssue.identifier}`);
    await expect(page.getByRole("region", { name: t("reviewTitle") })).toBeVisible();
    await expect(page.getByText(t("issueSelfCompletedBadge"), { exact: true })).toHaveCount(0);
  });
});
