import { execFileSync } from "node:child_process";
import { mkdir, writeFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import { expect, test, type Page } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { withMultiCLIDaemon } from "./support/daemon";
import { webUrl } from "./support/ports";
import { column, workspace, write } from "./support/work";

const gitEnv = { ...process.env, GIT_CONFIG_GLOBAL: "/dev/null", GIT_CONFIG_NOSYSTEM: "1" };
function git(repo: string, ...args: string[]) {
  execFileSync("git", ["-C", repo, "-c", "core.hooksPath=/dev/null", ...args], { env: gitEnv, timeout: 10_000 });
}

async function created<T>(page: Page, method: "POST" | "PUT" | "PATCH", path: string, workspaceId: string, data: object, status = 201) {
  const response = await write(page, method, path, workspaceId, data);
  expect(response.status(), path).toBe(status);
  return await response.json() as T;
}

test.use({ viewport: { width: 1440, height: 900 } });

test("self-completed issues show in insights and filters, and the checked setting judges the working run", async ({ page, context }) => {
  test.setTimeout(120_000);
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

  await test.step("Administrator changes the workspace setting to checked and an unverified working run defers then redirects to review on finish", async () => {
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
      status_key: "in_progress",
      assignee: { type: "agent", id: agent.id },
      completion_review: {
        rule: "checked",
        requested_status_key: "done",
        status_key: "in_progress",
        pending: true,
        reviewer: { id: me.user.id },
        delivery_submitted: true,
      },
    });
    expect(Boolean(moved2Body.self_completed)).toBe(false);
    expect((await page.request.post(`/api/daemon/runs/${run2.id}/finish`, {
      headers: daemonHeaders, data: { ...daemon, outcome: "completed", final_text: "Sent to review." },
    })).ok()).toBe(true);

    const settledGated = await (await page.request.get(`/api/issues/${gatedIssue.id}`, { headers })).json() as Record<string, unknown>;
    expect(settledGated).toMatchObject({
      status_key: "in_review",
      assignee: { type: "member", id: me.user.id },
    });
    expect(Boolean(settledGated.self_completed)).toBe(false);

    await page.goto(`/${ws.slug}/issues/${gatedIssue.identifier}`);
    await expect(page.getByRole("region", { name: t("reviewTitle") })).toBeVisible();
    await expect(page.getByText(t("issueSelfCompletedBadge"), { exact: true })).toHaveCount(0);
  });

  await test.step("Under checked, a working run on the fake executor passes a project verification command and completes on finish", async () => {
    await withMultiCLIDaemon(page, ws.id, async realDaemon => {
      const repo = join(dirname(realDaemon.projectDir), "checked-close-repo");
      await mkdir(repo, { recursive: true });
      git(repo, "init", "-q", "-b", "main");
      await writeFile(join(repo, "README.md"), "# Checked close\n");
      git(repo, "add", "README.md");
      git(repo, "-c", "user.name=Baton E2E", "-c", "user.email=e2e@example.test", "commit", "-q", "-m", "initial commit");

      const runtimes = await (await page.request.get("/api/runtimes", { headers })).json() as {
        runtimes: Array<{ id: string; machine_id: string }>;
      };
      const machineId = runtimes.runtimes.find(r => r.id === realDaemon.runtimes.codex)!.machine_id;
      const checkedProject = await created<{ id: string }>(page, "POST", "/api/projects", ws.id, { name: "Checked Executor" });
      await created(page, "POST", `/api/projects/${checkedProject.id}/resources`, ws.id, {
        kind: "local_directory",
        label: "checked-close-repo",
        ref: { machine_id: machineId, path: repo, mode: "worktree" },
        verification_policy: {
          checks: [{ name: "verify-file", command: "test -f verified.txt", timeout_seconds: 30 }],
          max_repair_attempts: 1,
          block_on_failure: true,
        },
      });
      const codexAgent = await created<{ id: string }>(page, "POST", "/api/agents", ws.id, {
        name: "Codex Checked Builder", runtime_id: realDaemon.runtimes.codex, model: "gpt-5.3-codex", max_concurrency: 1,
      });

      // Create an unowned agent-authored issue on checkedProject, then assign Codex Checked Builder.
      await created(page, "POST", "/api/issues", ws.id, {
        title: "Seed checked issue author", status_key: "in_progress", assignee: { type: "agent", id: agent.id },
      });
      const seedClaim = await page.request.post("/api/daemon/runs/claim", { headers: daemonHeaders, data: daemon });
      expect(seedClaim.status()).toBe(200);
      const { run: seedRun, run_token: seedToken } = await seedClaim.json() as { run: { id: string }; run_token: string };
      expect((await page.request.post(`/api/daemon/runs/${seedRun.id}/start`, {
        headers: daemonHeaders, data: { ...daemon, context_ack: { workspace_strategy: "repo_worktree", staged_skill_count: 0 } },
      })).ok()).toBe(true);
      const checkedIssueRes = await page.request.post("/api/issues", {
        headers: { ...headers, Authorization: `Bearer ${seedToken}` },
        data: { title: "[e2e:checked-close] Verified close by working run", status_key: "backlog" },
      });
      expect(checkedIssueRes.status()).toBe(201);
      const checkedIssue = await checkedIssueRes.json() as { id: string; identifier: string };
      expect((await page.request.post(`/api/daemon/runs/${seedRun.id}/finish`, {
        headers: daemonHeaders, data: { ...daemon, outcome: "completed", final_text: "Created checked issue." },
      })).ok()).toBe(true);

      await created(page, "PATCH", `/api/issues/${checkedIssue.id}`, ws.id, {
        project_id: checkedProject.id, owner_id: null,
      }, 200);
      await created(page, "PATCH", `/api/issues/${checkedIssue.id}`, ws.id, {
        assignee: { type: "agent", id: codexAgent.id }, status_key: "in_progress",
      }, 200);

      let finishedRunId = "";
      await expect.poll(async () => {
        const res = await page.request.get(`/api/issues/${checkedIssue.id}/runs`, { headers });
        const run = ((await res.json()) as { runs: Array<{ id: string; status: string; failure_message?: string }> }).runs[0];
        if (run?.status === "failed") throw new Error(`checked run failed: ${run.failure_message ?? ""}`);
        if (run?.status === "completed") finishedRunId = run.id;
        return run?.status;
      }, { timeout: 60_000 }).toBe("completed");

      const runDetail = await (await page.request.get(`/api/runs/${finishedRunId}`, { headers })).json() as { evidence?: string };
      expect(runDetail.evidence).toBe("checked");

      await expect.poll(async () => {
        const res = await page.request.get(`/api/issues/${checkedIssue.id}`, { headers });
        return await res.json() as { status_key?: string; self_completed?: boolean };
      }, { timeout: 10_000 }).toMatchObject({
        status_key: "done",
        self_completed: true,
      });

      await page.goto(`/${ws.slug}/issues/${checkedIssue.identifier}`);
      await expect(page.getByText(t("issueSelfCompletedBadge"), { exact: true }).first()).toBeVisible();
      await expect(page.getByRole("region", { name: t("reviewTitle") })).toHaveCount(0);
    });
  });
});
