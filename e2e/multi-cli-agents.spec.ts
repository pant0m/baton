import { expect, test as base, type Locator, type Page } from "@playwright/test";
import { paths } from "../packages/core/paths";
import { t } from "../packages/views/i18n";
import { withMultiCLIDaemon, type MultiCLITestDaemon } from "./support/daemon";
import { webUrl } from "./support/ports";
import { createIssue, workspace, write } from "./support/work";

type Owner = Awaited<ReturnType<typeof workspace>>;
type Run = {
  id: string; status: string; runtime_id: string; failure_message?: string;
  context_receipt: { daemon_ack: { workspace_strategy: string } | null } | null;
};
type ProviderList = { providers: { provider: string; status: string; auth_type?: string; reason?: string; model_count: number }[] };

// Host credentials the daemon inherits. Provider checks and run output must never carry them back.
const anthropicSecret = "e2e-anthropic-host-secret-111";
const openaiSecret = "e2e-openai-host-secret-222";
const engines = [
  { kind: "pi", label: "Pi", version: "1.6.1" },
  { kind: "claude", label: "Claude Code", version: "2.1.332" },
  { kind: "codex", label: "Codex", version: "0.171.0" },
] as const;

const test = base.extend<{ stack: { owner: Owner; daemon: MultiCLITestDaemon } }>({
  stack: async ({ page, context }, use) => {
    await context.route(url => url.origin !== webUrl, route => route.abort());
    const owner = await workspace(page);
    await withMultiCLIDaemon(page, owner.id, daemon => use({ owner, daemon }), {
      env: { ANTHROPIC_API_KEY: anthropicSecret, OPENAI_API_KEY: openaiSecret },
    });
  },
});

test.describe.configure({ timeout: 90_000 });
test.use({ actionTimeout: 10_000 });

async function get(page: Page, workspaceId: string, path: string) {
  const response = await page.request.get(path, { headers: { "X-Workspace-ID": workspaceId } });
  expect(response.status(), path).toBe(200);
  return response.text();
}

async function created<T>(page: Page, path: string, workspaceId: string, data: object) {
  const response = await write(page, "POST", path, workspaceId, data);
  expect(response.status(), path).toBe(201);
  return await response.json() as T;
}

// The badge text is the visible engine identity; the version follows it when the view shows one.
async function expectEngine(root: Locator, label: string, version?: string) {
  await expect(root.getByText(label, { exact: true }).first()).toBeVisible();
  if (version) await expect(root.getByText(version, { exact: true }).first()).toBeVisible();
}

test("one daemon registers Pi, Claude Code and Codex runtimes with live provider readiness", async ({ page, stack }) => {
  const { owner, daemon } = stack;

  await test.step("The runtimes page groups all CLIs under one machine row and expands per-CLI details", async () => {
    await page.goto(paths.runtimes(owner.slug));
    const machineRow = page.getByRole("row").filter({ hasText: daemon.machineName });
    await expect(machineRow).toHaveCount(1);
    await expect(machineRow.getByText(t("runtimeOnline"), { exact: true })).toBeVisible();
    for (const engine of engines) {
      await expectEngine(machineRow, engine.label);
    }

    await machineRow.getByRole("button", { name: t("runtimeExpandMachine", { name: daemon.machineName }), exact: true }).click();
    const detail = page.getByRole("region", { name: t("runtimeMachineCliList", { name: daemon.machineName }), exact: true });
    await expect(detail).toBeVisible();
    for (const engine of engines) {
      const item = detail.getByRole("listitem").filter({
        hasText: new RegExp(`${engine.kind} ${engine.version.replaceAll(".", "\\.")}`, "u"),
      });
      await expect(item).toHaveCount(1);
      await expectEngine(item, engine.label, engine.version);
      await expect(item.getByText(t("runtimeOnline"), { exact: true })).toBeVisible();
    }
  });

  await test.step("Claude Code and Codex report ready providers without any credential", async () => {
    const expected = {
      // Claude Code lists its models only on demand, so its provider status does not count them.
      claude: { provider: "anthropic", status: "ready", auth_type: "oauth", model_count: 0 },
      codex: { provider: "openai", status: "ready", auth_type: "oauth", model_count: 2 },
    } as const;
    for (const kind of ["claude", "codex"] as const) {
      const body = await get(page, owner.id, `/api/runtimes/${daemon.runtimes[kind]}/providers`);
      for (const secret of [anthropicSecret, openaiSecret, "max_20x", "subscriptionType", "Logged in using"]) {
        expect(body).not.toContain(secret);
      }
      const { providers } = JSON.parse(body) as ProviderList;
      expect(providers).toEqual([expect.objectContaining(expected[kind])]);
    }
  });
});

test("Claude Code and Codex agents show their CLI and complete issue runs with a context receipt", async ({ page, stack }) => {
  const { owner, daemon } = stack;
  const agents = {
    claude: { name: "Claude Code reviewer", model: "claude-sonnet-4-6", thinking: "high", effort: "high" },
    codex: { name: "Codex implementer", model: "gpt-5.3-codex", thinking: "medium", effort: "medium" },
  } as const;
  const ids = {} as Record<keyof typeof agents, string>;

  await test.step("Create one agent per CLI and a squad that mixes them", async () => {
    for (const kind of ["claude", "codex"] as const) {
      const agent = agents[kind];
      ({ id: ids[kind] } = await created<{ id: string }>(page, "/api/agents", owner.id, {
        name: agent.name, runtime_id: daemon.runtimes[kind], instructions: "Review the release work.",
        model: agent.model, thinking_level: agent.thinking, max_concurrency: 1,
      }));
    }
  });
  const { squad } = await created<{ squad: { id: string } }>(page, "/api/squads", owner.id, {
    name: "Mixed CLI squad", leader_agent_id: ids.claude,
    members: [
      { member_type: "agent", member_id: ids.claude, role: "Lead the review" },
      { member_type: "agent", member_id: ids.codex, role: "Implement the fix" },
    ],
  });

  await test.step("The agents list, agent pages and squad roster show each CLI", async () => {
    await page.goto(paths.agents(owner.slug));
    for (const [kind, label] of [["claude", "Claude Code"], ["codex", "Codex"]] as const) {
      const row = page.getByRole("row").filter({ has: page.getByText(agents[kind].name, { exact: true }) });
      await expectEngine(row, label);
    }
    for (const [kind, label] of [["claude", "Claude Code"], ["codex", "Codex"]] as const) {
      await page.goto(paths.agent(owner.slug, ids[kind]));
      await expect(page.getByRole("heading", { name: agents[kind].name, exact: true }).first()).toBeVisible();
      await expectEngine(page.locator("main"), label);
    }
    await page.goto(paths.squad(owner.slug, squad.id));
    await expect(page.getByRole("heading", { name: "Mixed CLI squad", exact: true }).first()).toBeVisible();
    await expectEngine(page.locator("main"), "Claude Code");
    await expectEngine(page.locator("main"), "Codex");
  });

  const cases = [
    { kind: "claude", label: "Claude Code", version: "2.1.332", toolName: "Bash", tokens: "200", cost: "$0.0021" },
    { kind: "codex", label: "Codex", version: "0.171.0", toolName: "command_execution", tokens: "185", cost: t("runUnknown") },
  ] as const;
  const issues = [] as { kind: keyof typeof agents; identifier: string; id: string }[];
  await test.step("Assign one issue to each agent", async () => {
    await page.goto(paths.issues(owner.slug));
    for (const { kind } of cases) {
      const issue = await createIssue(page, `Review release notes on ${agents[kind].name}`, {
        status: "in_progress", assignee: `agent:${ids[kind]}`,
      });
      issues.push({ kind, ...issue });
    }
  });

  for (const engine of cases) {
    const agent = agents[engine.kind];
    const issue = issues.find(item => item.kind === engine.kind)!;
    const reply = `${engine.label} reviewed ${issue.identifier} with ${agent.model} at ${agent.effort} effort following the agent instructions.`;

    const run = await test.step(`The ${engine.label} run completes on its own runtime`, async () => {
      let run: Run | undefined;
      await expect.poll(async () => {
        run = (JSON.parse(await get(page, owner.id, `/api/issues/${issue.id}/runs`)) as { runs: Run[] }).runs[0];
        if (run?.status === "failed") throw new Error(`Run failed: ${run.failure_message ?? ""}`);
        return run?.status;
      }, { timeout: 30_000 }).toBe("completed");
      expect(run!.runtime_id).toBe(daemon.runtimes[engine.kind]);
      const body = await get(page, owner.id, `/api/runs/${run!.id}`);
      for (const secret of [anthropicSecret, openaiSecret]) expect(body).not.toContain(secret);
      expect((JSON.parse(body) as Run).context_receipt?.daemon_ack).toMatchObject({ workspace_strategy: "scratch" });
      return run!;
    });

    await test.step(`The ${engine.label} run page shows output, usage and the context receipt`, async () => {
      await page.goto(paths.run(owner.slug, run.id));
      await expect(page.getByText(t("runCompleted"), { exact: true }).first()).toBeVisible();
      const header = page.locator("header").filter({ has: page.getByRole("heading", { name: t("runDetail"), exact: true }) });
      await expectEngine(header, engine.label, engine.version);
      const total = (key: "runUsageTotal" | "runUsageReportedCost") => header.locator("dl > div")
        .filter({ has: page.getByText(t(key), { exact: true }) }).locator("dd");
      await expect(total("runUsageTotal")).toHaveText(engine.tokens);
      await expect(total("runUsageReportedCost")).toHaveText(engine.cost);

      const receipt = page.getByRole("region", { name: t("runContext"), exact: true });
      await expect(receipt).toBeVisible();
      await expect(receipt.getByText(t("runContextAcked"), { exact: true })).toBeVisible();
      await expect(receipt.getByText(t("runContextStrategyScratch"), { exact: true })).toBeVisible();
      await expect(receipt.getByText(agent.model, { exact: true })).toBeVisible();

      const steps = page.getByRole("list", { name: t("runSteps"), exact: true });
      const stepType = page.getByRole("combobox", { name: t("runStepType"), exact: true });
      await expect(steps.getByRole("button", { name: new RegExp(engine.toolName, "u") })).toHaveCount(1);
      await stepType.selectOption("tool");
      await expect(page.getByText(`Viewed ${issue.identifier}`)).toBeVisible();
      await stepType.selectOption("text");
      await expect(page.getByText(reply)).toBeVisible();

      const text = await page.locator("body").textContent() ?? "";
      for (const secret of [anthropicSecret, openaiSecret]) expect(text).not.toContain(secret);
    });
  }
});
