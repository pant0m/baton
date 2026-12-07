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
  execFileSync("git", ["-C", repo, "-c", "core.hooksPath=/dev/null", ...args], { env: gitEnv, timeout: 10_000 });
}

async function post(page: Page, wsId: string, path: string, data: object) {
  const res = await write(page, "POST", path, wsId, data);
  if (!res.ok()) throw new Error(`POST ${path} -> ${res.status()} ${await res.text()}`);
  return await res.json() as Record<string, unknown>;
}

const idOf = (body: Record<string, unknown>, key: string) => ((body[key] as { id?: string } | undefined)?.id ?? body.id) as string;

type VerificationResult = { name: string; passed: boolean; attempt: number; source?: string; baseline?: boolean };
type RunSummary = {
  id: string;
  status: string;
  failure_message?: string;
  evidence?: string | null;
  evidence_checks?: number;
  verification_results?: VerificationResult[];
};

test.use({ viewport: { width: 1440, height: 900 } });

test("issue done checks run with a baseline, fail once, pass after repair and show in the sidebar", async ({ page, context }) => {
  test.setTimeout(120_000);
  await context.route(url => url.origin !== webUrl, route => route.abort());
  const owner = await workspace(page);

  await withMultiCLIDaemon(page, owner.id, async daemon => {
    const repo = join(dirname(daemon.projectDir), "done-checks-repo");
    await mkdir(repo, { recursive: true });
    git(repo, "init", "-q", "-b", "main");
    await writeFile(join(repo, "README.md"), "# Done checks\n");
    git(repo, "add", "README.md");
    git(repo, "-c", "user.name=Baton E2E", "-c", "user.email=e2e@example.test", "commit", "-q", "-m", "initial commit");

    const runtimes = await (await page.request.get("/api/runtimes", { headers: { "X-Workspace-ID": owner.id } })).json() as {
      runtimes: Array<{ id: string; machine_id: string }>;
    };
    const machineId = runtimes.runtimes.find(r => r.id === daemon.runtimes.codex)!.machine_id;
    const projectId = idOf(await post(page, owner.id, "/api/projects", { name: "Done checks" }), "project");
    await post(page, owner.id, `/api/projects/${projectId}/resources`, {
      kind: "local_directory", label: "done-checks-repo", ref: { machine_id: machineId, path: repo, mode: "worktree" },
    });
    const agentId = idOf(await post(page, owner.id, "/api/agents", {
      name: "Codex Builder", runtime_id: daemon.runtimes.codex, model: "gpt-5.3-codex", max_concurrency: 1,
    }), "agent");
    const issue = await post(page, owner.id, "/api/issues", { title: "Ship the fix", project_id: projectId }) as { id: string; identifier: string };

    await page.goto(`/${owner.slug}/issues/${issue.identifier}`);
    const section = page.getByRole("region", { name: t("issueDoneChecks") });
    await section.getByRole("button", { name: t("issueDoneChecksAdd") }).click();
    const form = section.getByRole("group", { name: t("issueDoneChecks") });
    await form.getByLabel(t("issueDoneCheckName")).fill("fixed");
    await form.getByLabel(t("issueDoneCheckCommand")).fill("grep -qx fixed status.txt");
    await form.getByRole("button", { name: t("issueDoneCheckAdd") }).click();
    await form.getByLabel(t("issueDoneCheckName")).nth(1).fill("readme");
    await form.getByLabel(t("issueDoneCheckCommand")).nth(1).fill("test -f README.md");
    await form.getByRole("button", { name: t("save") }).click();
    await expect(form).toBeHidden();
    await expect(section.getByRole("listitem")).toHaveCount(2);
    await expect(section.getByText(t("issueDoneCheckNotRun"))).toHaveCount(2);

    const assigned = await write(page, "PATCH", `/api/issues/${issue.id}`, owner.id, {
      assignee: { type: "agent", id: agentId }, status_key: "in_progress",
    });
    expect(assigned.ok(), await assigned.text()).toBe(true);

    let run: RunSummary | undefined;
    await expect.poll(async () => {
      const res = await page.request.get(`/api/issues/${issue.id}/runs`, { headers: { "X-Workspace-ID": owner.id } });
      run = ((await res.json()) as { runs: RunSummary[] }).runs[0];
      if (run?.status === "failed") throw new Error(`run failed: ${run.failure_message ?? ""}`);
      return run?.status;
    }, { timeout: 60_000 }).toBe("completed");
    const detail = await (await page.request.get(`/api/runs/${run!.id}`, { headers: { "X-Workspace-ID": owner.id } })).json() as
      RunSummary & { run?: RunSummary };
    const runDetail = detail.run ?? detail;
    expect(runDetail).toMatchObject({ evidence: "checked", evidence_checks: 1 });
    const results = (runDetail.verification_results ?? []).map(r => [r.name, r.passed, r.attempt, r.source ?? "", r.baseline ?? false]);
    expect(results).toEqual([
      ["fixed", false, 0, "issue", true], ["readme", true, 0, "issue", true],
      ["fixed", false, 1, "issue", false], ["readme", true, 1, "issue", false],
      ["fixed", true, 2, "issue", false], ["readme", true, 2, "issue", false],
    ]);

    const fixed = section.getByRole("listitem").filter({ hasText: "fixed" });
    const readme = section.getByRole("listitem").filter({ hasText: "readme" });
    await expect(fixed.getByText(t("issueDoneCheckPassed"))).toBeVisible({ timeout: 15_000 });
    await expect(fixed.getByText(t("issueDoneCheckPassedAtBaseline"))).toHaveCount(0);
    await expect(readme.getByText(t("issueDoneCheckPassedAtBaseline"))).toBeVisible();

    await page.goto(`/${owner.slug}/runs/${run!.id}`);
    await expect(page.getByText(t("runEvidenceChecked", { count: 1 }), { exact: true })).toBeVisible();
    const verificationRegion = page.getByRole("region", { name: t("runVerificationHeading") });
    await expect(verificationRegion.getByText(t("runVerificationSummary", { passed: 1, total: 1 }), { exact: true })).toBeVisible();
    await expect(verificationRegion.getByText(t("issueDoneCheckPassedAtBaseline"))).toHaveCount(2);
  });
});
