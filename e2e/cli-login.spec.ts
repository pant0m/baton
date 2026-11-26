import { execFileSync, spawn, spawnSync } from "node:child_process";
import { mkdtemp, readFile, rm, stat, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { delimiter, join } from "node:path";
import { fileURLToPath } from "node:url";
import { expect, test } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { account, signUp } from "./support/browser";
import { childEnv } from "./support/child-env";
import { serverUrl, webUrl } from "./support/ports";

const baton = fileURLToPath(new URL("../server/bin/baton", import.meta.url));

test("baton login completes through the browser and saves a private token", async ({ page }) => {
  const workspace = account();
  await signUp(page, workspace);
  const home = await mkdtemp(join(tmpdir(), "baton-e2e-"));
  try {
    // Baton invokes the OS opener directly, so keep it inside the temporary home.
    for (const name of ["open", "xdg-open"]) {
      await writeFile(join(home, name), "#!/bin/sh\nexit 0\n", { mode: 0o700 });
    }
    const env = { ...childEnv(), BATON_HOME: home, BATON_TOKEN: "", PATH: `${home}${delimiter}${process.env.PATH}` };
    for (const [key, value] of [["server_url", serverUrl], ["app_url", webUrl]] as const) {
      execFileSync(baton, ["config", "set", key, value], { env, timeout: 5000 });
    }

    const login = spawn(baton, ["login"], { env, stdio: ["ignore", "pipe", "pipe"] });
    let stdout = "";
    let stderr = "";
    let spawnError: Error | undefined;
    login.stdout.setEncoding("utf8").on("data", (chunk: string) => { stdout += chunk; });
    login.stderr.setEncoding("utf8").on("data", (chunk: string) => { stderr += chunk; });
    login.on("error", (error) => { spawnError = error; });
    const exit = new Promise<number | null>((resolve) => login.once("close", resolve));
    try {
      await expect.poll(() => {
        if (spawnError || login.exitCode !== null) throw spawnError ?? new Error("baton login exited before authorization");
        return stdout.includes("\n");
      }).toBe(true);
      const url = new URL(stdout.slice(0, stdout.indexOf("\n")));
      expect(url.origin).toBe(webUrl);
      expect(url.pathname).toBe("/cli-auth");
      await page.goto(url.href);
      await page.getByRole("button", { name: t("authorize"), exact: true }).click();
      await expect.poll(() => login.exitCode).toBe(0);
      expect(await exit).toBe(0);

      const config = join(home, "config.json");
      expect((await stat(config)).mode & 0o777).toBe(0o600);
      const { token } = JSON.parse(await readFile(config, "utf8")) as { token: string };
      expect(typeof token === "string" && /^bat_[0-9a-f]{40}$/.test(token)).toBe(true);
      expect(stdout.includes(token)).toBe(false);
      expect(stderr.includes(token)).toBe(false);

      const whoami = spawnSync(baton, ["whoami"], { env, encoding: "utf8", timeout: 5000 });
      if (whoami.error) throw whoami.error;
      expect(whoami.status).toBe(0);
      expect(whoami.stdout.includes(token)).toBe(false);
      expect(whoami.stderr.includes(token)).toBe(false);
      expect(whoami.stdout).toContain(workspace.email);
      expect(whoami.stdout).toContain(`Workspace: ${workspace.name}`);
    } finally {
      login.kill("SIGKILL");
      await exit;
    }
  } finally {
    await rm(home, { recursive: true, force: true });
  }
});

test("a tampered CLI link shows an error and cannot be authorized", async ({ page }) => {
  await signUp(page, account());
  await page.goto(`/cli-auth?port=80&state=${"a".repeat(64)}&name=Baton`);
  await expect(page.getByText(t("cliInvalid"))).toBeVisible();
  await expect(page.getByRole("button", { name: t("authorize"), exact: true })).toHaveCount(0);
});
