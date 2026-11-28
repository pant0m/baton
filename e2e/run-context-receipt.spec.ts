import { expect, test, type Page } from "@playwright/test";
import { format, t, tCollab } from "../packages/views/i18n";
import { withDaemon } from "./support/daemon";
import { webUrl } from "./support/ports";
import { createIssue, workspace, write } from "./support/work";

type Run = {
  id: string; status: string; failure_message?: string;
  context_receipt: { daemon_ack: { workspace_strategy: string; staged_skill_count: number } | null } | null;
};

const agentSecret = "e2e-agent-secret-val-abc";
const headerSecret = "e2e-mcp-secret-token-xyz";
const envSecret = "e2e-mcp-secret-val-xyz";
const secrets = [agentSecret, headerSecret, envSecret];
const skillName = "receipt-check";

async function created<T>(page: Page, method: "POST" | "PUT", path: string, workspaceId: string, data: object, status = 201) {
  const response = await write(page, method, path, workspaceId, data);
  expect(response.status(), path).toBe(status);
  return await response.json() as T;
}

test("the run page shows the context the daemon received without any secret value", async ({ page, context }) => {
  test.setTimeout(90_000);
  await context.route(url => url.origin !== webUrl, route => route.abort());
  const owner = await workspace(page);

  await withDaemon(page, owner.id, async daemon => {
    const agent = await test.step("Configure an agent with secrets, a skill and shared MCP servers", async () => {
      const agent = await created<{ id: string }>(page, "POST", "/api/agents", owner.id, {
        name: "Receipt checker", runtime_id: daemon.runtimeId, instructions: "Check what the run received.",
        model: "baton-e2e/fake-pi-1.6.1", thinking_level: "high", max_concurrency: 1,
        env_vars: { AGENT_ENV_KEY: agentSecret },
      });
      const skill = await created<{ id: string }>(page, "POST", "/api/skills", owner.id, {
        name: skillName, description: "Check a run's delivered context.", content: "Verify the delivered context.\n",
        files: [{ rel_path: "scripts/verify.sh", content: "#!/bin/sh\nexit 0\n" }],
      });
      await created(page, "PUT", `/api/agents/${agent.id}/skills/${skill.id}`, owner.id, { enabled: true }, 200);
      const servers = [
        { name: "receipt_http", transport: "http", url: "http://127.0.0.1:1/mcp", headers: { Authorization: `Bearer ${headerSecret}` } },
        { name: "receipt_stdio", transport: "stdio", command: "/bin/false", env: { MCP_SECRET_KEY: envSecret } },
      ];
      for (const server of servers) {
        const { id } = await created<{ id: string }>(page, "POST", "/api/mcp-servers", owner.id, server);
        await created(page, "PUT", `/api/agents/${agent.id}/mcp-servers/${id}`, owner.id, { enabled: true }, 200);
      }
      return agent;
    });

    const run = await test.step("Run an issue on the real daemon and fake Pi", async () => {
      const issue = await createIssue(page, "[e2e:receipt] Check the delivered context", {
        status: "in_progress", assignee: `agent:${agent.id}`,
      });
      let run: Run | undefined;
      await expect.poll(async () => {
        const response = await page.request.get(`/api/issues/${issue.id}/runs`, { headers: { "X-Workspace-ID": owner.id } });
        expect(response.status()).toBe(200);
        run = ((await response.json()) as { runs: Run[] }).runs[0];
        if (run?.status === "failed") throw new Error(`Run failed: ${run.failure_message ?? ""}`);
        return run?.status;
      }, { timeout: 30_000 }).toBe("completed");
      return run!;
    });

    await test.step("The run API carries the daemon's acknowledgement and no secret value", async () => {
      const response = await page.request.get(`/api/runs/${run.id}`, { headers: { "X-Workspace-ID": owner.id } });
      expect(response.status()).toBe(200);
      const body = await response.text();
      for (const secret of secrets) expect(body).not.toContain(secret);
      const { context_receipt: receipt } = JSON.parse(body) as Run;
      expect(receipt?.daemon_ack).toMatchObject({ workspace_strategy: "scratch", staged_skill_count: 1 });
      for (const key of ["AGENT_ENV_KEY", "Authorization", "MCP_SECRET_KEY"]) expect(body).toContain(key);
    });

    await test.step("The run page lists what was received and redacts every value", async () => {
      await page.goto(`/${owner.slug}/runs/${run.id}`);
      await expect(page.getByText(t("runCompleted"), { exact: true }).first()).toBeVisible();
      const receipt = page.getByRole("region", { name: tCollab("runContext"), exact: true });
      await expect(receipt).toBeVisible();
      await expect(receipt.getByText(tCollab("runContextAcked"), { exact: true })).toBeVisible();
      await expect(receipt.getByText(tCollab("runContextStrategyScratch"), { exact: true })).toBeVisible();
      await expect(receipt.getByText("baton-e2e/fake-pi-1.6.1", { exact: true })).toBeVisible();
      await expect(receipt.getByText(t("agentThinkingHigh"), { exact: true })).toBeVisible();
      await expect(receipt.getByRole("list", { name: tCollab("runContextEnvKeys"), exact: true }))
        .toHaveText("AGENT_ENV_KEY");

      const skills = receipt.getByRole("region", { name: tCollab("runContextSkills"), exact: true });
      await expect(skills.getByText(skillName, { exact: true })).toBeVisible();
      await expect(skills.getByText(format(tCollab("runContextSkillFiles"), { count: 1 }), { exact: true })).toBeVisible();

      const mcp = receipt.getByRole("region", { name: tCollab("runContextMcp"), exact: true });
      await expect(mcp.getByText("receipt_http", { exact: true })).toBeVisible();
      await expect(mcp.getByRole("list", { name: `receipt_http ${tCollab("runContextMcpHeaderKeys")}`, exact: true }))
        .toHaveText("Authorization");
      await expect(mcp.getByText("receipt_stdio", { exact: true })).toBeVisible();
      await expect(mcp.getByRole("list", { name: `receipt_stdio ${tCollab("runContextMcpEnvKeys")}`, exact: true }))
        .toHaveText("MCP_SECRET_KEY");

      const text = await page.locator("body").textContent() ?? "";
      for (const secret of secrets) expect(text).not.toContain(secret);
    });
  });
});
