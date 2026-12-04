import { execFileSync } from "node:child_process";
import { mkdir, writeFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import { expect, test, type Page } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { withMultiCLIDaemon } from "./support/daemon";
import { webUrl } from "./support/ports";
import { workspace, write } from "./support/work";

const gitEnv = { ...process.env, GIT_CONFIG_GLOBAL: "/dev/null", GIT_CONFIG_NOSYSTEM: "1" };
function git(repo: string, ...args: string[]) {
  return execFileSync("git", ["-C", repo, "-c", "core.hooksPath=/dev/null", ...args], {
    env: gitEnv, encoding: "utf8", timeout: 10_000,
  }).trim();
}

async function createRepo(path: string) {
  await mkdir(path, { recursive: true });
  git(path, "init", "-q", "-b", "main");
  await writeFile(join(path, "README.md"), "# Verification Repo\n");
  git(path, "add", "README.md");
  git(path, "-c", "user.name=Baton E2E", "-c", "user.email=e2e@example.test", "commit", "-q", "-m", "initial commit");
}

async function apiPost<T>(page: Page, wsId: string, endpoint: string, data?: object): Promise<T> {
  const res = await write(page, "POST", endpoint, wsId, data);
  if (!res.ok()) {
    throw new Error(`POST ${endpoint} -> ${res.status()} ${await res.text()}`);
  }
  const text = await res.text();
  return (text ? JSON.parse(text) : undefined) as T;
}

type RunSummary = {
  id: string;
  status: string;
  branch_name?: string;
  failure_message?: string;
  verification_results?: Array<{ name: string; passed: boolean; exit_code: number; attempt: number }>;
};

test.use({ viewport: { width: 1440, height: 900 } });

test("real daemon + server + UI: v0.8.1 universal plugin hooks (Codex & Claude) + v0.8.0 redacted diff + inline comment return without extra reason", async ({ page, context }) => {
  test.setTimeout(150_000);
  await context.route(url => url.origin !== webUrl, route => route.abort());
  const owner = await workspace(page);
  const meOwner = await (await page.request.get("/api/me")).json() as { user: { id: string; name: string } };

  await withMultiCLIDaemon(page, owner.id, async daemon => {
    const repo = join(dirname(daemon.projectDir), "plugin-hooks-repo");
    await createRepo(repo);

    // Review-gated workflow so we can inspect the real daemon-captured diff & click Return with line comments!
    const wfRes = await apiPost<{ id?: string; workflow?: { id: string } }>(page, owner.id, "/api/workflows", {
      name: "v0.8.1 全量验收流",
      steps: [
        { status_key: "backlog" },
        { status_key: "todo" },
        { status_key: "in_progress" },
        {
          status_key: "in_review",
          requires_review: true,
          handler: { type: "member", id: meOwner.user.id },
          instructions: "审查真实执行端捕获的 Diff 并验证行级批注退回。",
          next_status_key: "done",
          back_status_key: "in_progress",
        },
        { status_key: "done" },
        { status_key: "cancelled" },
      ],
    });
    const wfId = wfRes.workflow?.id ?? wfRes.id!;

    const projRes = await apiPost<{ id?: string; project?: { id: string } }>(page, owner.id, "/api/projects", {
      name: "Universal Hooks Project",
      workflow_id: wfId,
    });
    const projId = projRes.project?.id ?? projRes.id!;

    // Attach local git repository in worktree mode (machine_id matches daemon)
    const runtimesBody = await (await page.request.get("/api/runtimes", { headers: { "X-Workspace-ID": owner.id } })).json() as {
      runtimes: Array<{ id: string; machine_id: string }>;
    };
    const codexMachineId = runtimesBody.runtimes.find(r => r.id === daemon.runtimes.codex)!.machine_id;
    await apiPost(page, owner.id, `/api/projects/${projId}/resources`, {
      kind: "local_directory",
      label: "plugin-hooks-repo",
      ref: { machine_id: codexMachineId, path: repo, mode: "worktree" },
    });

    // Install custom plugin with direct executable shebang script (tests 0700 staging!),
    // enforce_turn review hook, blocking PreComplete command, and advisory Stop command + prompt!
    const pluginRes = await apiPost<{ id?: string; plugin?: { id: string } }>(page, owner.id, "/api/plugins", {
      name: "universal-harness-e2e",
      version: "1.0.0",
      description: "Verifies universal PreComplete/Stop hooks across Codex and Claude",
      manifest_json: { name: "universal-harness-e2e", version: "1.0.0" },
      hooks_json: {
        hooks: {
          PreComplete: [{
            matcher: "*",
            hooks: [
              {
                type: "prompt",
                prompt: "Audit changes and write audited marker.",
                when: "on_code_change",
                enforce_turn: true,
              },
              {
                type: "command",
                name: "script-check",
                command: "\"${CLAUDE_PLUGIN_ROOT}/scripts/check.sh\"",
                timeout: 15,
                when: "on_code_change",
              },
            ],
          }],
          Stop: [{
            matcher: "*",
            hooks: [
              {
                type: "command",
                name: "advisory-stop",
                command: "echo advisory-stop-ran; exit 1",
                timeout: 15,
              },
              {
                type: "prompt",
                prompt: "Verify changelog before stopping.",
              },
            ],
          }],
        },
      },
      files: [
        {
          rel_path: "scripts/check.sh",
          content: "#!/bin/sh\nset -eu\ntest -z \"${BATON_RUN_TOKEN:-}\"\ngrep -q '^audited$' audit.txt\ngrep -q '^fixed$' status.txt\necho plugin-script-passed\n",
        },
      ],
    });
    const pluginId = pluginRes.plugin?.id ?? pluginRes.id!;

    // Create Codex (non-native-hook) and Claude (native-hook) agents and bind the plugin to both!
    const codexAgentRes = await apiPost<{ id?: string; agent?: { id: string } }>(page, owner.id, "/api/agents", {
      name: "Codex Universal Builder",
      runtime_id: daemon.runtimes.codex,
      model: "gpt-5.3-codex",
      instructions: "Implement feature and satisfy all plugin harness gates.",
      max_concurrency: 1,
    });
    const codexAgentId = codexAgentRes.agent?.id ?? codexAgentRes.id!;

    const claudeAgentRes = await apiPost<{ id?: string; agent?: { id: string } }>(page, owner.id, "/api/agents", {
      name: "Claude Native Builder",
      runtime_id: daemon.runtimes.claude,
      model: "claude-sonnet-4-6",
      instructions: "Implement feature and satisfy all plugin harness gates.",
      max_concurrency: 1,
    });
    const claudeAgentId = claudeAgentRes.agent?.id ?? claudeAgentRes.id!;

    const bindCodex = await write(page, "PUT", `/api/agents/${codexAgentId}/plugins/${pluginId}`, owner.id, {});
    expect(bindCodex.ok(), await bindCodex.text()).toBe(true);
    const bindClaude = await write(page, "PUT", `/api/agents/${claudeAgentId}/plugins/${pluginId}`, owner.id, {});
    expect(bindClaude.ok(), await bindClaude.text()).toBe(true);

    // 1. Real Codex daemon run: enforces review turn -> fails PreComplete attempt 1 -> repairs -> passes attempt 2 -> runs advisory Stop -> uploads redacted diff!
    const codexIssue = await apiPost<{ id: string; identifier: string }>(page, owner.id, "/api/issues", {
      title: "[e2e:plugin-hooks] Codex universal plugin hooks & diff",
      project_id: projId,
      status_key: "in_progress",
      assignee: { type: "agent", id: codexAgentId },
    });

    let codexRun: RunSummary | undefined;
    await expect.poll(async () => {
      const res = await page.request.get(`/api/issues/${codexIssue.id}/runs`, { headers: { "X-Workspace-ID": owner.id } });
      expect(res.status()).toBe(200);
      codexRun = ((await res.json()) as { runs: RunSummary[] }).runs[0];
      if (codexRun?.status === "failed") {
        throw new Error(`Codex run failed unexpectedly: ${codexRun.failure_message ?? ""}`);
      }
      return codexRun?.status;
    }, { timeout: 45_000 }).toBe("completed");

    // Fetch full run detail + events to assert exact plugin hook results!
    const codexDetail = await (await page.request.get(`/api/runs/${codexRun!.id}`, {
      headers: { "X-Workspace-ID": owner.id },
    })).json() as RunSummary & { run?: RunSummary };
    const vResults = (codexDetail.run ?? codexDetail).verification_results ?? [];
    expect(vResults.some(v => v.name === "plugin:universal-harness-e2e:script-check" && !v.passed && v.attempt === 1)).toBe(true);
    expect(vResults.some(v => v.name === "plugin:universal-harness-e2e:script-check" && v.passed && v.attempt === 2)).toBe(true);
    expect(vResults.some(v => v.name === "plugin:universal-harness-e2e:advisory-stop" && !v.passed)).toBe(true);

    const codexEvents = await (await page.request.get(`/api/runs/${codexRun!.id}/events`, {
      headers: { "X-Workspace-ID": owner.id },
    })).json() as { events: Array<{ kind: string; payload: { name?: string } }> };
    expect(codexEvents.events.some(e => e.kind === "tool_start" && e.payload?.name === "baton_plugin_hook:review")).toBe(true);
    expect(codexEvents.events.some(e => e.kind === "tool_end" && e.payload?.name === "baton_verify:plugin:universal-harness-e2e:script-check")).toBe(true);

    // Verify Run Detail page renders cleanly in Chromium!
    await page.goto(`/${owner.slug}/runs/${codexRun!.id}`);
    await expect(page.getByText(t("runCompleted"), { exact: true }).first()).toBeVisible({ timeout: 10_000 });
    await expect(page.getByText(codexRun!.branch_name!, { exact: true }).first()).toBeVisible();

    // 2. Real Claude daemon run: executes PreComplete via daemon harness and SKIPS Stop (zero double execution)!
    const claudeIssue = await apiPost<{ id: string; identifier: string }>(page, owner.id, "/api/issues", {
      title: "[e2e:plugin-hooks] Claude native hooks dedup",
      project_id: projId,
      status_key: "in_progress",
      assignee: { type: "agent", id: claudeAgentId },
    });

    let claudeRun: RunSummary | undefined;
    await expect.poll(async () => {
      const res = await page.request.get(`/api/issues/${claudeIssue.id}/runs`, { headers: { "X-Workspace-ID": owner.id } });
      expect(res.status()).toBe(200);
      claudeRun = ((await res.json()) as { runs: RunSummary[] }).runs[0];
      if (claudeRun?.status === "failed") {
        throw new Error(`Claude run failed unexpectedly: ${claudeRun.failure_message ?? ""}`);
      }
      return claudeRun?.status;
    }, { timeout: 45_000 }).toBe("completed");

    const claudeDetail = await (await page.request.get(`/api/runs/${claudeRun!.id}`, {
      headers: { "X-Workspace-ID": owner.id },
    })).json() as RunSummary & { run?: RunSummary };
    const claudeChecks = (claudeDetail.run ?? claudeDetail).verification_results ?? [];
    expect(claudeChecks).toHaveLength(1);
    expect(claudeChecks[0]!.name).toBe("plugin:universal-harness-e2e:script-check");
    expect(claudeChecks[0]!.passed).toBe(true);
    expect(claudeChecks.some(v => v.name.includes("advisory-stop"))).toBe(false);

    // 3. Move Codex's issue to in_review -> verify real daemon-captured diff -> select feature.go tab -> add/delete inline comments -> ACTUAL Return with EMPTY general reason!
    await apiPost(page, owner.id, `/api/issues/${codexIssue.id}/move`, {
      status_key: "in_review",
      review_summary: "请审查 Codex 真实执行端捕获的 Diff。",
    });

    await page.goto(`/${owner.slug}/issues/${codexIssue.identifier}`);
    await page.getByRole("button", { name: t("reviewTitle"), exact: true }).click();
    const diffRegion = page.getByRole("region", { name: t("reviewDiffTitle") });
    await expect(diffRegion).toBeVisible({ timeout: 10_000 });
    await diffRegion.getByRole("tab", { name: /feature\.go/u }).click();
    await expect(diffRegion.getByText("func Answer() int")).toBeVisible({ timeout: 10_000 });

    // Add 2 inline review comments on feature.go (L4 and L5), delete L5, leave L4 active!
    await diffRegion.getByRole("button", { name: t("reviewDiffAddCommentOnLine", { line: 4 }) }).first().click();
    await diffRegion.getByLabel(t("reviewDiffCommentLabel")).fill("请为 Answer() 增加边界条件单元测试。");
    await diffRegion.getByRole("button", { name: t("reviewDiffCommentSubmit") }).click();
    await expect(diffRegion.getByText("请为 Answer() 增加边界条件单元测试。")).toBeVisible({ timeout: 10_000 });

    await diffRegion.getByRole("button", { name: t("reviewDiffAddCommentOnLine", { line: 5 }) }).first().click();
    await diffRegion.getByLabel(t("reviewDiffCommentLabel")).fill("临时测试批注，稍后删除。");
    await diffRegion.getByRole("button", { name: t("reviewDiffCommentSubmit") }).click();
    await expect(diffRegion.getByText("临时测试批注，稍后删除。")).toBeVisible({ timeout: 10_000 });

    // Delete the second comment via UI button!
    await diffRegion.getByRole("button", { name: t("reviewDiffCommentDeleteNamed", { line: 5 }) }).click();
    await expect(diffRegion.getByText("临时测试批注，稍后删除。")).toBeHidden({ timeout: 10_000 });

    // Leave general reason textarea EMPTY and click Return with 1 inline comment (verifies our fix in issue-reviews.tsx)!
    const returnBtn = page.getByRole("button", { name: t("reviewReturnWithComments", { count: 1 }) });
    await expect(returnBtn).toBeEnabled({ timeout: 10_000 });
    await returnBtn.click();

    // Verify issue actually moved back to in_progress AND structured [feature.go:L4] comment was written!
    await expect.poll(async () => {
      const res = await page.request.get(`/api/issues/${codexIssue.id}`, { headers: { "X-Workspace-ID": owner.id } });
      const data = await res.json() as { issue?: { status_key: string }; status_key?: string };
      return data.issue?.status_key ?? data.status_key;
    }, { timeout: 15_000 }).toBe("in_progress");

    const reviewsRes = await (await page.request.get(`/api/issues/${codexIssue.id}/reviews`, {
      headers: { "X-Workspace-ID": owner.id },
    })).json() as {
      reviews: Array<{
        state: string;
        decision_reason: string;
        id: string;
      }>;
    };
    const returnedRound = reviewsRes.reviews.find(r => r.state === "returned");
    expect(returnedRound).toBeTruthy();
    expect(returnedRound!.decision_reason).toContain("[feature.go:L4]");
    const lean = await page.request.get(`/api/issues/${codexIssue.id}/reviews?format=lean`, {
      headers: { "X-Workspace-ID": owner.id },
    });
    expect((await lean.json()).reviews.find((r: { id: string }) => r.id === returnedRound!.id).decision_reason).toBe("");
    const roundDiff = await page.request.get(`/api/issues/${codexIssue.id}/reviews/${returnedRound!.id}/diff`, {
      headers: { "X-Workspace-ID": owner.id },
    });
    expect(roundDiff.ok()).toBeTruthy();
    expect((await roundDiff.json()).line_comments).toEqual([
      expect.objectContaining({
        file_path: "feature.go",
        line_number: 4,
        body: "请为 Answer() 增加边界条件单元测试。",
      }),
    ]);

    // 4. Verify fail-closed secret redaction end-to-end with a secret-containing commit!
    const secretIssue = await apiPost<{ id: string; identifier: string }>(page, owner.id, "/api/issues", {
      title: "[e2e:plugin-hooks-secret] Verify fail-closed secret redaction",
      project_id: projId,
      status_key: "in_progress",
      assignee: { type: "agent", id: codexAgentId },
    });
    await expect.poll(async () => {
      const res = await page.request.get(`/api/issues/${secretIssue.id}/runs`, { headers: { "X-Workspace-ID": owner.id } });
      return ((await res.json()) as { runs: RunSummary[] }).runs[0]?.status;
    }, { timeout: 45_000 }).toBe("completed");
    await apiPost(page, owner.id, `/api/issues/${secretIssue.id}/move`, {
      status_key: "in_review",
      review_summary: "验证敏感凭据自动脱敏门禁。",
    });
    await page.goto(`/${owner.slug}/issues/${secretIssue.identifier}`);
    await page.getByRole("button", { name: t("reviewTitle"), exact: true }).click();
    const secretDiffRegion = page.getByRole("region", { name: t("reviewDiffTitle") });
    await expect(secretDiffRegion).toBeVisible({ timeout: 10_000 });
    await expect(secretDiffRegion.getByText(t("reviewDiffSecretRedacted"))).toBeVisible({ timeout: 10_000 });
    await expect(secretDiffRegion.getByText("sk-" + "ant-api03-secret-token-should-be-redacted-1234567890abcdef")).toHaveCount(0);
  });
});

test("v0.8.0 deep end-to-end: multi-hop failover persistence & Inbox notice, Diamond DAG, Run Compare tabs, Chat Synthesis -> created DAG & Git Plugin validation", async ({ page }) => {
  test.setTimeout(120_000);
  const owner = await workspace(page);

  // Register 3 online runtimes (claude, codex, pi) to test 2-hop failover chain!
  const tokenRes = await apiPost<{ token: string }>(page, owner.id, "/api/tokens", { name: "v081-verify-daemon" });
  const daemonHeaders = { Authorization: `Bearer ${tokenRes.token}`, "X-Workspace-ID": owner.id };
  const regRes = await page.request.post("/api/daemon/register", {
    headers: daemonHeaders,
    data: {
      machine_id: "e2e-v081-host",
      machine_name: "MacBook-Verify-v081",
      boot_id: "55555555-5555-4555-8555-555555555555",
      daemon_secret: "e2e-v081-secret-1234567890abcdef1234",
      runtimes: [
        { cli_kind: "claude", cli_version: "2.1.12", max_concurrency: 2 },
        { cli_kind: "codex", cli_version: "0.171.0", max_concurrency: 2 },
        { cli_kind: "pi", cli_version: "1.6.1", max_concurrency: 2 },
      ],
    },
  });
  expect(regRes.ok(), await regRes.text()).toBe(true);
  const { runtimes } = await regRes.json() as { runtimes: Array<{ id: string; cli_kind: string; generation: number }> };
  const claudeRt = runtimes.find(r => r.cli_kind === "claude")!;
  const codexRt = runtimes.find(r => r.cli_kind === "codex")!;
  const piRt = runtimes.find(r => r.cli_kind === "pi")!;

  const agentRes = await apiPost<{ id?: string; agent?: { id: string } }>(page, owner.id, "/api/agents", {
    name: "三引擎接力工程师",
    runtime_id: claudeRt.id,
    model: "claude-sonnet-4-6",
  });
  const agentId = agentRes.agent?.id ?? agentRes.id!;

  // 1. Configure 2 Failover Hops in UI -> Save -> Reload page -> Reopen dialog -> verify persistence!
  await page.goto(`/${owner.slug}/agents/${agentId}`);
  await page.getByRole("button", { name: t("agentMoreActions"), exact: true }).click();
  await page.getByRole("menuitem", { name: t("agentRuntimeSettings"), exact: true }).click();
  let dlg = page.getByRole("dialog", { name: t("agentSettingsDialogLabel") });
  await dlg.getByRole("button", { name: t("agentSettingsTabFailover") }).first().click();

  // Hop 1: Codex gpt-5.4
  await dlg.getByRole("button", { name: t("agentFailoverAddHop") }).click();
  await dlg.getByLabel(t("agentFailoverRuntime")).nth(0).selectOption(codexRt.id);
  await dlg.getByLabel(t("agentFailoverModel")).nth(0).fill("gpt-5.4");

  // Hop 2: Pi fake-pi-1.6.1
  await dlg.getByRole("button", { name: t("agentFailoverAddHop") }).click();
  await dlg.getByLabel(t("agentFailoverRuntime")).nth(1).selectOption(piRt.id);
  await dlg.getByLabel(t("agentFailoverModel")).nth(1).fill("fake-pi-1.6.1");

  await dlg.getByRole("button", { name: t("save") }).click();
  await expect(dlg.getByText(t("agentSettingsUnsavedBadge"))).toBeHidden({ timeout: 10_000 });
  await dlg.getByRole("button", { name: t("close") }).click();

  // Reload & verify persistence!
  await page.reload();
  await page.getByRole("button", { name: t("agentMoreActions"), exact: true }).click();
  await page.getByRole("menuitem", { name: t("agentRuntimeSettings"), exact: true }).click();
  dlg = page.getByRole("dialog", { name: t("agentSettingsDialogLabel") });
  await dlg.getByRole("button", { name: t("agentSettingsTabFailover") }).first().click();
  await expect(dlg.getByLabel(t("agentFailoverModel")).nth(0)).toHaveValue("gpt-5.4");
  await expect(dlg.getByLabel(t("agentFailoverModel")).nth(1)).toHaveValue("fake-pi-1.6.1");
  await dlg.getByRole("button", { name: t("close") }).click();

  // Trigger issue -> Hop 0 (Claude) quota_exceeded -> Hop 1 (Codex) transient -> Hop 2 (Pi) completed!
  await apiPost<{ id: string; identifier: string }>(page, owner.id, "/api/issues", {
    title: "三引擎多跳降级验证",
    status_key: "in_progress",
    assignee: { type: "agent", id: agentId },
  });

  // Hop 0 on Claude
  const c0 = await page.request.post("/api/daemon/runs/claim", {
    headers: daemonHeaders, data: { runtime_id: claudeRt.id, generation: claudeRt.generation },
  });
  expect(c0.status()).toBe(200);
  const run0 = (await c0.json() as { run: { id: string } }).run.id;
  await page.request.post(`/api/daemon/runs/${run0}/start`, {
    headers: daemonHeaders, data: { runtime_id: claudeRt.id, generation: claudeRt.generation },
  });
  await page.request.post(`/api/daemon/runs/${run0}/events`, {
    headers: daemonHeaders,
    data: {
      runtime_id: claudeRt.id, generation: claudeRt.generation,
      events: [{ seq: 1, kind: "tool_start", payload: { callId: "t1", name: "grep_search" }, created_at: new Date().toISOString() }],
    },
  });
  const f0 = await (await page.request.post(`/api/daemon/runs/${run0}/finish`, {
    headers: daemonHeaders,
    data: { runtime_id: claudeRt.id, generation: claudeRt.generation, outcome: "failed", failure_kind: "permanent", failure_code: "quota_exceeded", failure_message: "429 quota exceeded" },
  })).json() as { retry_run_id: string };
  expect(f0.retry_run_id).toBeTruthy();

  // Hop 1 on Codex -> fail with transient to trigger Hop 2!
  const c1 = await page.request.post("/api/daemon/runs/claim", {
    headers: daemonHeaders, data: { runtime_id: codexRt.id, generation: codexRt.generation },
  });
  expect(c1.status()).toBe(200);
  const b1 = await c1.json() as { run: { id: string; route_index: number; effective_model: string } };
  expect(b1.run.id).toBe(f0.retry_run_id);
  expect(b1.run.route_index).toBe(1);
  expect(b1.run.effective_model).toBe("gpt-5.4");
  await page.request.post(`/api/daemon/runs/${b1.run.id}/start`, {
    headers: daemonHeaders, data: { runtime_id: codexRt.id, generation: codexRt.generation },
  });
  const f1 = await (await page.request.post(`/api/daemon/runs/${b1.run.id}/finish`, {
    headers: daemonHeaders,
    data: { runtime_id: codexRt.id, generation: codexRt.generation, outcome: "failed", failure_kind: "transient", failure_code: "transient", failure_message: "upstream 503" },
  })).json() as { retry_run_id: string };
  expect(f1.retry_run_id).toBeTruthy();

  // Hop 2 on Pi -> complete!
  const c2 = await page.request.post("/api/daemon/runs/claim", {
    headers: daemonHeaders, data: { runtime_id: piRt.id, generation: piRt.generation },
  });
  expect(c2.status()).toBe(200);
  const b2 = await c2.json() as { run: { id: string; route_index: number; effective_model: string } };
  expect(b2.run.id).toBe(f1.retry_run_id);
  expect(b2.run.route_index).toBe(2);
  expect(b2.run.effective_model).toBe("fake-pi-1.6.1");
  await page.request.post(`/api/daemon/runs/${b2.run.id}/start`, {
    headers: daemonHeaders, data: { runtime_id: piRt.id, generation: piRt.generation },
  });
  await page.request.post(`/api/daemon/runs/${b2.run.id}/events`, {
    headers: daemonHeaders,
    data: {
      runtime_id: piRt.id, generation: piRt.generation,
      events: [
        { seq: 1, kind: "tool_start", payload: { callId: "t1", name: "grep_search" }, created_at: new Date().toISOString() },
        { seq: 2, kind: "tool_start", payload: { callId: "t2", name: "edit_file" }, created_at: new Date().toISOString() },
      ],
    },
  });
  await page.request.post(`/api/daemon/runs/${b2.run.id}/finish`, {
    headers: daemonHeaders,
    data: { runtime_id: piRt.id, generation: piRt.generation, outcome: "completed", final_text: "Hop 2 Pi 接力成功完成。" },
  });

  // A failover keeps the work going, so it asks nothing of a person and stays out of the inbox.
  await page.goto(`/${owner.slug}/inbox`);
  await expect(page.getByRole("heading", { level: 1, name: t("inboxTitle") })).toBeVisible({ timeout: 10_000 });
  await expect(page.getByText(t("inboxKindRunFailover"))).toHaveCount(0);

  // 2. Run Replay Compare: verify BOTH Metrics tab AND Tool Call Diff tab across Hop 0 vs Hop 2!
  await page.goto(`/${owner.slug}/runs/compare?left=${run0}&right=${b2.run.id}`);
  await expect(page.getByRole("heading", { name: t("runCompareTitle") })).toBeVisible({ timeout: 10_000 });
  await expect(page.getByText("fake-pi-1.6.1").first()).toBeVisible();
  await page.getByRole("button", { name: t("runCompareTabTools") }).click();
  await expect(page.getByText("grep_search").first()).toBeVisible();
  await expect(page.getByText("edit_file").first()).toBeVisible();

  // 3. Diamond DAG Swimlane (A -> B, A -> C, B + C -> D) on BOTH Issue Detail & Squad Detail!
  const squadRes = await apiPost<{ id?: string; squad?: { id: string } }>(page, owner.id, "/api/squads", {
    name: "菱形编排验收小队",
    mode: "leader_dispatch",
    leader_agent_id: agentId,
    members: [{ member_type: "agent", member_id: agentId, role: "架构队长" }],
  });
  const squadId = squadRes.squad?.id ?? squadRes.id!;

  const epic = await apiPost<{ id: string; identifier: string }>(page, owner.id, "/api/issues", {
    title: "菱形 DAG 编排总任务",
    assignee: { type: "squad", id: squadId },
    status_key: "in_progress",
  });
  const nodeA = await apiPost<{ id: string; identifier: string }>(page, owner.id, "/api/issues", { title: "A: 设计协议", parent_id: epic.id, status_key: "done" });
  const nodeB = await apiPost<{ id: string; identifier: string }>(page, owner.id, "/api/issues", { title: "B: 后端实现", parent_id: epic.id, status_key: "in_progress" });
  const nodeC = await apiPost<{ id: string; identifier: string }>(page, owner.id, "/api/issues", { title: "C: 前端界面", parent_id: epic.id, status_key: "in_progress" });
  const nodeD = await apiPost<{ id: string; identifier: string }>(page, owner.id, "/api/issues", { title: "D: 联调发布", parent_id: epic.id, status_key: "todo" });
  await apiPost(page, owner.id, `/api/issues/${nodeB.id}/dependencies`, { blocker: nodeA.id });
  await apiPost(page, owner.id, `/api/issues/${nodeC.id}/dependencies`, { blocker: nodeA.id });
  await apiPost(page, owner.id, `/api/issues/${nodeD.id}/dependencies`, { blocker: nodeB.id });
  await apiPost(page, owner.id, `/api/issues/${nodeD.id}/dependencies`, { blocker: nodeC.id });

  const graphRes = await (await page.request.get(`/api/issues/${epic.id}/subtask-graph`, {
    headers: { "X-Workspace-ID": owner.id },
  })).json() as { nodes: unknown[]; edges: unknown[] };
  expect(graphRes.nodes).toHaveLength(4);
  expect(graphRes.edges).toHaveLength(4);

  await page.goto(`/${owner.slug}/issues/${epic.identifier}`);
  await page.getByRole("button", { name: t("subIssueViewDag") }).click();
  await expect(page.getByText(t("dagStageLabel", { stage: 1 }))).toBeVisible({ timeout: 10_000 });
  await expect(page.getByText(t("dagStageLabel", { stage: 2 }))).toBeVisible();
  await expect(page.getByText(t("dagStageLabel", { stage: 3 }))).toBeVisible();
  await expect(page.getByText("B: 后端实现")).toBeVisible();
  await expect(page.getByText("C: 前端界面")).toBeVisible();
  await expect(page.locator("svg path").first()).toBeVisible();

  await page.goto(`/${owner.slug}/squads/${squadId}`);
  await expect(page.getByText(t("squadActiveDagTitle"))).toBeVisible({ timeout: 10_000 });
  await expect(page.getByText("D: 联调发布")).toBeVisible();

  // 4. Multi-Turn Chat Synthesis -> Edit subtask -> Atomic Publish -> Click created parent link -> Verify DAG created!
  const chatRes = await apiPost<{ id?: string; chat?: { id: string } }>(page, owner.id, "/api/chats", {
    agent_id: agentId,
    title: "原子任务包沉淀测试",
    visibility: "workspace",
  });
  const chatId = chatRes.chat?.id ?? chatRes.id!;
  await apiPost(page, owner.id, `/api/chats/${chatId}/messages`, {
    body: "我们需要发布插件桥接功能。\n\n验收标准：\n- [ ] 覆盖全 14 款 CLI\n- [ ] 无重复执行 Stop Hook\n\n步骤：\n1. 编写 daemon 钩子桥接器\n2. 补充全链路集成测试",
  });

  await page.goto(`/${owner.slug}/chats/${chatId}`);
  await page.getByRole("button", { name: t("chatMoreActions"), exact: true }).click();
  await page.getByRole("menuitem", { name: t("chatSynthesisOpen"), exact: true }).click();
  const synDlg = page.getByRole("dialog", { name: t("chatSynthesisDialogTitle") });
  await expect(synDlg).toBeVisible({ timeout: 10_000 });
  await expect(synDlg.locator("input").filter({ hasText: /^$/ }).first()).toBeVisible({ timeout: 10_000 });
  await expect(synDlg.getByText("编写 daemon 钩子桥接器").first()).toBeVisible({ timeout: 10_000 });
  await synDlg.getByRole("button", { name: t("chatSynthesisPublishSubmit") }).click();
  await expect(synDlg.getByText(t("chatSynthesisReceiptTitle"))).toBeVisible({ timeout: 10_000 });

  // Click the created parent issue link in receipt and verify the newly created subtasks & DAG exist!
  const parentLink = synDlg.locator("a").first();
  await expect(parentLink).toBeVisible();
  await parentLink.click();
  await expect(page).toHaveURL(new RegExp(`/${owner.slug}/issues/`), { timeout: 10_000 });
  await expect(page.getByRole("link", { name: /编写 daemon 钩子桥接器/u })).toBeVisible({ timeout: 10_000 });
  await expect(page.getByRole("link", { name: /补充全链路集成测试/u })).toBeVisible();

  // 5. Git Plugin Import Dialog client validation + SSRF rejection check!
  await page.goto(`/${owner.slug}/settings/plugins`);
  await page.getByRole("button", { name: t("pluginsGitInstallButton") }).click();
  const gitDlg = page.getByRole("dialog", { name: t("pluginsGitDialogTitle") });
  await gitDlg.getByLabel(t("pluginsGitUrlLabel")).fill("http://127.0.0.1/evil/repo");
  await gitDlg.getByRole("button", { name: t("pluginsGitPreviewAction") }).click();
  await expect(gitDlg.getByText(t("pluginsGitUrlInvalid"))).toBeVisible({ timeout: 5_000 });
  await page.keyboard.press("Escape");
});
