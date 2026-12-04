import { expect, test } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { withDaemon } from "./support/daemon";
import { webUrl } from "./support/ports";
import { createIssue, workspace, write } from "./support/work";

type Run = {
  id: string;
  status: string;
  failure_message?: string;
  context_receipt: {
    skills: { id: string; name: string; file_count: number }[];
    daemon_ack: { workspace_strategy: string; staged_skill_count: number } | null;
  } | null;
};

test("server-delivered built-in chief skill and composed instructions work across issue receipt and chat runs", async ({ page, context }) => {
  test.setTimeout(90_000);
  await context.route(url => url.origin !== webUrl, route => route.abort());
  const owner = await workspace(page);

  await withDaemon(page, owner.id, async () => {
    const agentsRes = await page.request.get("/api/agents", { headers: { "X-Workspace-ID": owner.id } });
    expect(agentsRes.status()).toBe(200);
    const { agents } = await agentsRes.json() as { agents: { id: string; is_chief_of_staff: boolean }[] };
    const chief = agents.find(agent => agent.is_chief_of_staff);
    expect(chief).toBeDefined();

    const run = await test.step("Run a Chief of Staff issue and verify built-in skill delivery and receipt", async () => {
      const issue = await createIssue(page, "[e2e:chief-skill] Verify server-delivered built-in skill", {
        status: "in_progress",
        assignee: `agent:${chief!.id}`,
      });
      let latest: Run | undefined;
      await expect.poll(async () => {
        const response = await page.request.get(`/api/issues/${issue.id}/runs`, { headers: { "X-Workspace-ID": owner.id } });
        expect(response.status()).toBe(200);
        latest = ((await response.json()) as { runs: Run[] }).runs[0];
        if (latest?.status === "failed") throw new Error(`Run failed: ${latest.failure_message ?? ""}`);
        return latest?.status;
      }, { timeout: 30_000 }).toBe("completed");
      return latest!;
    });

    await test.step("Run API and run page list baton-chief-of-staff in the context receipt", async () => {
      const response = await page.request.get(`/api/runs/${run.id}`, { headers: { "X-Workspace-ID": owner.id } });
      expect(response.status()).toBe(200);
      const detail = await response.json() as Run;
      expect(detail.context_receipt?.skills[0]).toMatchObject({ name: "baton-chief-of-staff", file_count: 0 });
      expect(detail.context_receipt?.daemon_ack).toMatchObject({ workspace_strategy: "scratch", staged_skill_count: 1 });

      await page.goto(`/${owner.slug}/runs/${run.id}`);
      const receipt = page.getByRole("region", { name: t("runContext"), exact: true });
      await expect(receipt).toBeVisible();
      const skills = receipt.getByRole("region", { name: t("runContextSkills"), exact: true });
      await expect(skills.getByText("baton-chief-of-staff", { exact: true })).toBeVisible();
    });

    await test.step("Chief of Staff chat receives server-composed instructions and cached built-in skill without duplication", async () => {
      const createdChat = await write(page, "POST", "/api/chats", owner.id, { agent_id: chief!.id });
      expect(createdChat.status()).toBe(201);
      const { chat } = await createdChat.json() as { chat: { id: string } };
      await page.goto(`/${owner.slug}/chats/${chat.id}`);

      const composer = page.getByLabel(t("chatComposerLabel"), { exact: true });
      await composer.fill("Verify server-delivered chief skill");
      await composer.press("Enter");
      await expect(page.getByText("Verified server-delivered chief skill and non-duplicated instructions.", { exact: true })).toBeVisible({ timeout: 30_000 });
    });
  });
});
