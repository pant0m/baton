import { execFileSync } from "node:child_process";
import { existsSync } from "node:fs";
import { mkdir, writeFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import { expect, test, type Locator, type Page } from "@playwright/test";
import { t, type MessageKey } from "../packages/views/i18n";
import { withDaemon } from "./support/daemon";
import { webUrl } from "./support/ports";
import { createIssue, workspace, write } from "./support/work";

type Run = { id: string; status: string; branch_name?: string; failure_message?: string };
type Key = MessageKey;
const button = (root: Page | Locator, key: Key) => root.getByRole("button", { name: t(key), exact: true });
const field = (root: Page | Locator, key: Key) => root.getByLabel(t(key), { exact: true });
const escape = (text: string) => text.replace(/[.*+?^${}()|[\]\\]/gu, "\\$&");

// The test's own git calls must not pick up the developer's global config (signing, hooks, templates).
const gitEnv = { ...process.env, GIT_CONFIG_GLOBAL: "/dev/null", GIT_CONFIG_NOSYSTEM: "1" };
function git(repo: string, ...args: string[]) {
  return execFileSync("git", ["-C", repo, "-c", "core.hooksPath=/dev/null", ...args], {
    env: gitEnv, encoding: "utf8", timeout: 10_000,
  }).trim();
}

async function createRepository(path: string) {
  await mkdir(path, { recursive: true });
  git(path, "init", "-q", "-b", "main");
  await writeFile(join(path, "README.md"), "# Release repository\n");
  git(path, "add", "README.md");
  git(path, "-c", "user.name=Baton E2E", "-c", "user.email=e2e@example.test", "commit", "-q", "-m", "initial commit");
}

async function setMode(page: Page, select: Locator, mode: "in_place" | "worktree") {
  const patched = page.waitForResponse(response => /^\/api\/projects\/[\w-]+\/resources\/[\w-]+$/u.test(new URL(response.url()).pathname) &&
    response.request().method() === "PATCH");
  await select.selectOption(mode);
  expect((await patched).status()).toBe(200);
  await expect(select).toHaveValue(mode);
}

test("a local git directory in worktree mode delivers the run's work on a task branch", async ({ page, context }) => {
  test.setTimeout(90_000);
  await context.route(url => url.origin !== webUrl, route => route.abort());
  const owner = await workspace(page);

  await withDaemon(page, owner.id, async daemon => {
    const repo = join(dirname(daemon.projectDir), "release-repo");
    await createRepository(repo);

    await test.step("The runtime list marks the daemon as worktree capable", async () => {
      await page.goto(`/${owner.slug}/runtimes`);
      const row = page.getByRole("row").filter({ hasText: daemon.machineName });
      await expect(row.getByText(t("runtimeOnline"), { exact: true })).toBeVisible();
      await expect(row.getByText(t("runtimeWorktreeCapable"), { exact: true })).toBeVisible();
    });

    const projectId = await test.step("Attach the git repository with worktree preselected", async () => {
      await page.goto(`/${owner.slug}/projects`);
      await expect(page.getByText(t("projectEmptyTitle"), { exact: true })).toBeVisible();
      await button(page, "projectCreate").click();
      await field(page.getByRole("dialog"), "projectCreateTitle").fill("Worktree project");
      await button(page.getByRole("dialog"), "projectCreateSubmit").click();
      await expect(page.getByRole("heading", { name: "Worktree project", exact: true })).toBeVisible();
      const id = new URL(page.url()).pathname.split("/").at(-1)!;

      await button(page, "projectAddLocalDirectory").click();
      const picker = page.getByRole("dialog", { name: t("projectAddLocalDirectory"), exact: true });
      await field(picker, "projectMachine").selectOption(daemon.runtimeId);
      const worktree = picker.getByRole("radio", { name: new RegExp(`^${escape(t("projectWorktree"))}`, "u") });
      const inPlace = picker.getByRole("radio", { name: new RegExp(`^${escape(t("projectInPlace"))}`, "u") });
      // A plain folder stays in place; a git repository switches the default to worktree.
      await picker.getByRole("button", { name: "example-project", exact: true }).click();
      await expect(field(picker, "projectDirectoryManualPath")).toHaveValue(daemon.projectDir);
      await expect(inPlace).toBeChecked();
      await button(picker, "projectDirectoryParent").click();
      await picker.getByRole("button", { name: "release-repo", exact: true }).click();
      await expect(field(picker, "projectDirectoryManualPath")).toHaveValue(repo);
      await expect(worktree).toBeEnabled();
      await expect(worktree).toBeChecked();
      await button(picker, "projectChooseCurrentDirectory").click();
      await expect(picker).toBeHidden();
      await expect(page.getByText(repo, { exact: true })).toBeVisible();
      return id;
    });

    await test.step("Switch the attached directory's mode and back", async () => {
      const select = page.getByRole("combobox", { name: `${t("projectDirectoryMode")} ${repo}`, exact: true });
      await expect(select).toHaveValue("worktree");
      await setMode(page, select, "in_place");
      await page.reload();
      await expect(select).toHaveValue("in_place");
      await setMode(page, select, "worktree");
    });

    await test.step("Run an agent in an isolated worktree and see its branch on the run page", async () => {
      const response = await write(page, "POST", "/api/agents", owner.id, {
        name: "Worktree builder", runtime_id: daemon.runtimeId, instructions: "Draft release notes.", max_concurrency: 1,
      });
      expect(response.status()).toBe(201);
      const agent = await response.json() as { id: string };

      await page.goto(`/${owner.slug}/issues`);
      const issue = await createIssue(page, "[e2e:worktree] Draft the release notes", {
        status: "in_progress", assignee: `agent:${agent.id}`, project: projectId,
      });
      let run: Run | undefined;
      await expect.poll(async () => {
        const runs = await page.request.get(`/api/issues/${issue.id}/runs`, { headers: { "X-Workspace-ID": owner.id } });
        expect(runs.status()).toBe(200);
        run = ((await runs.json()) as { runs: Run[] }).runs[0];
        if (run?.status === "failed") throw new Error(`Run failed: ${run.failure_message ?? ""}`);
        return run?.status;
      }, { timeout: 30_000 }).toBe("completed");
      const branch = run?.branch_name ?? "";
      // One branch per issue, shared by every agent that works on it.
      expect(branch).toBe(`baton/${issue.identifier.toLowerCase()}`);

      await page.goto(`/${owner.slug}/runs/${run!.id}`);
      await expect(page.getByText(t("runCompleted"), { exact: true }).first()).toBeVisible();
      const delivered = page.locator("dl > div").filter({ has: page.getByText(t("runBranch"), { exact: true }) });
      await expect(delivered.getByText(branch, { exact: true })).toBeVisible();
      await expect(delivered.getByRole("button", { name: t("runCopyBranch"), exact: true })).toBeVisible();
      // The daemon's start acknowledgement reports the same isolated branch in the context receipt.
      const receipt = page.getByRole("region", { name: t("runContext"), exact: true });
      await expect(receipt.getByText(t("runContextAcked"), { exact: true })).toBeVisible();
      await expect(receipt.getByText(t("runContextStrategyLocalWorktree"), { exact: true })).toBeVisible();
      await expect(receipt.getByText(branch, { exact: true })).toBeVisible();

      // The work lives on the task branch; the user's main checkout is untouched and the
      // reusable issue slot stays detached so WarmPool can reuse its cwd without locking the branch.
      const deliveredRef = `refs/baton/delivered/${owner.id}/${issue.id}`;
      await expect.poll(() => git(repo, "for-each-ref", "--format=%(objectname)", deliveredRef)).toBe(git(repo, "rev-parse", branch));
      expect(git(repo, "show", `${deliveredRef}:release-notes.md`)).toBe("Drafted in an isolated worktree.");
      expect(existsSync(join(repo, "release-notes.md"))).toBe(false);
      expect(git(repo, "rev-parse", "--abbrev-ref", "HEAD")).toBe("main");
      expect(git(repo, "status", "--porcelain")).toBe("");
      const worktreeList = git(repo, "worktree", "list", "--porcelain");
      expect(worktreeList).not.toContain(`branch refs/heads/${branch}`);
      const slotEntries = worktreeList.split("\n\n").filter(entry => entry.includes(`/slot-${issue.id}/wt`));
      expect(slotEntries).toHaveLength(1);
      expect(slotEntries[0]).toContain("\ndetached");
      // Because the reusable slot detached HEAD, the user's repo can freely check out the task branch.
      git(repo, "checkout", branch);
      git(repo, "checkout", "main");
    });
  });
});
