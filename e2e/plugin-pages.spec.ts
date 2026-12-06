import { randomUUID } from "node:crypto";
import { expect, test } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { account, verifyEmail } from "./support/browser";
import { workspace, write } from "./support/work";

test("installed plugin pages show the viewer's issue statistics and run-written data", async ({ page, browser, baseURL }) => {
  test.setTimeout(120_000);
  const owner = await workspace(page);
  const project = await write(page, "POST", "/api/projects", owner.id, { name: "Insight project" });
  expect(project.status()).toBe(201);
  const projectId: string = (await project.json()).id;
  await page.goto(`/${owner.slug}/settings/plugins`);
  const extensions = page.getByRole("group", { name: t("pluginExtensions"), exact: true });
  await expect(extensions).toHaveCount(0);
  await page.getByRole("button", { name: t("pluginsImportButton") }).click();
  const dialog = page.getByRole("dialog", { name: t("pluginsImportDialogTitle") });
  await dialog.getByLabel(t("pluginsImportManifestLabel")).fill(JSON.stringify({ name: "issue-report", version: "1.0.0" }));
  const filters = { q: "Insight sample" };
  const count = { type: "number", title: "Matching issues", source: { kind: "issue_stats", filters } };
  const table = { type: "table", title: "Issue rows", source: { kind: "issues", filters } };
  const manifest = {
    version: 1, pages: [
      { id: "overview", title: "Workspace report", mount: "workspace", rows: [[count, { type: "number", title: "External score", source: { kind: "plugin_data", key: "score" } }], [table]] },
      { id: "project", title: "Project report", mount: "project", rows: [[count], [table]] },
    ]
  };
  await dialog.locator("input[type=file]").setInputFiles({ name: "baton-ui.json", mimeType: "application/json", buffer: Buffer.from(JSON.stringify(manifest)) });
  const preview = dialog.getByRole("region", { name: t("pluginPreviewPages") });
  await expect(preview.getByText("Workspace report")).toBeVisible();
  await expect(preview.getByText("Project report")).toBeVisible();
  await expect(preview).toContainText(t("pluginSourceStats"));
  await expect(preview).toContainText(t("pluginSourceData"));
  const installed = page.waitForResponse(res => new URL(res.url()).pathname === "/api/plugins" && res.request().method() === "POST");
  await dialog.getByRole("button", { name: t("pluginsImportSubmit") }).click();
  const install = await installed;
  expect(install.status()).toBe(201);
  const pluginId: string = (await install.json()).id;
  await page.goto(`/${owner.slug}/issues`);
  await expect(extensions.getByRole("link", { name: "Workspace report" })).toBeVisible();

  const pat = await write(page, "POST", "/api/tokens", owner.id, { name: "Plugin test runtime" });
  const headers = { Authorization: `Bearer ${(await pat.json()).token}`, "X-Workspace-ID": owner.id };
  const register = await page.request.post("/api/daemon/register", {
    headers, data: {
      machine_id: "plugin-page-test", machine_name: "Test runtime", boot_id: randomUUID(), daemon_secret: randomUUID(),
      runtimes: [{ cli_kind: "codex", cli_version: "1", max_concurrency: 1 }],
    }
  });
  expect(register.status()).toBe(200);
  const runtime = (await register.json()).runtimes[0];
  const agent = await write(page, "POST", "/api/agents", owner.id, { name: "Report writer", runtime_id: runtime.id });
  const agentId: string = (await agent.json()).id;
  expect((await write(page, "PUT", `/api/agents/${agentId}/plugins/${pluginId}`, owner.id, { enabled: true })).ok()).toBe(true);
  expect((await write(page, "POST", "/api/issues", owner.id, { title: "Insight sample inside", project_id: projectId, assignee: { type: "agent", id: agentId } })).status()).toBe(201);
  expect((await write(page, "POST", "/api/issues", owner.id, { title: "Insight sample outside" })).status()).toBe(201);
  const claim = await page.request.post("/api/daemon/runs/claim", { headers, data: { runtime_id: runtime.id, generation: runtime.generation } });
  expect(claim.status()).toBe(200);
  const runToken: string = (await claim.json()).run_token;
  const result = await page.request.put(`/api/plugins/${pluginId}/data/score`, { headers: { Authorization: `Bearer ${runToken}` }, data: { value: { value: 17 } } });
  expect(result.status()).toBe(204);

  await extensions.getByRole("link", { name: "Workspace report" }).click();
  const route = `/${owner.slug}/x/${pluginId}/overview`;
  await expect(page).toHaveURL(route);
  await expect(page.getByRole("heading", { name: "Matching issues" }).locator("..")).toContainText("2");
  await expect(page.getByRole("heading", { name: "External score" }).locator("..")).toContainText("17");
  const rows = page.getByRole("table", { name: "Issue rows" });
  await expect(rows.getByText("Insight sample outside")).toBeVisible();
  await expect(rows.getByText("Insight sample inside")).toBeVisible();
  await page.goto(`/${owner.slug}/projects/${projectId}`);
  await page.getByRole("tab", { name: "Project report" }).click();
  await expect(rows.getByText("Insight sample inside")).toBeVisible();
  await expect(rows.getByText("Insight sample outside")).toHaveCount(0);
  await expect(page.getByRole("heading", { name: "Matching issues" }).locator("..")).toContainText("1");

  await page.reload();
  await expect(rows.getByText("Insight sample inside")).toBeVisible();
  await page.getByRole("tab", { name: t("projectTabTasks") }).click();
  await expect(page).toHaveURL(`/${owner.slug}/projects/${projectId}`);
  await expect(page.getByRole("heading", { name: "Matching issues" })).toHaveCount(0);

  const guest = account();
  const invited = await write(page, "POST", "/api/workspace/invites", owner.id, { email: guest.email, role: "guest", project_ids: [projectId] });
  expect(invited.status()).toBe(201);
  const context = await browser.newContext({ baseURL });
  try {
    const guestPage = await context.newPage();
    await guestPage.goto(new URL((await invited.json()).invite_url).pathname);
    await guestPage.getByRole("button", { name: t("inviteLoginToJoin") }).click();
    await verifyEmail(guestPage, guest.email);
    await guestPage.getByRole("button", { name: t("inviteJoinWorkspace") }).click();
    await expect(guestPage).toHaveURL(`/${owner.slug}/issues`);
    await guestPage.goto(`/${owner.slug}/projects/${projectId}`);
    await expect(guestPage.getByRole("tab", { name: t("projectTabTasks") })).toBeVisible();
    await expect(guestPage.getByRole("tab", { name: "Project report" })).toHaveCount(0);
    await expect(guestPage.getByRole("group", { name: t("pluginExtensions") })).toHaveCount(0);
    expect((await guestPage.request.get("/api/plugins/pages", { headers: { "X-Workspace-ID": owner.id } })).status()).toBe(403);
    await guestPage.goto(route);
    await expect(guestPage).toHaveURL(`/${owner.slug}/issues`);
  } finally {
    await context.close();
  }
  expect((await write(page, "PATCH", `/api/plugins/${pluginId}`, owner.id, { enabled: false })).status()).toBe(200);
  await page.goto(route);
  await expect(page.getByText(t("pluginPageUnavailable"))).toBeVisible();
  await expect(extensions).toHaveCount(0);
  await page.goto(`/${owner.slug}/projects/${projectId}?tab=x/${pluginId}/project`);
  await expect(page.getByText(t("pluginPageUnavailable"))).toBeVisible();
  await expect(page.getByRole("tab", { name: "Project report" })).toHaveCount(0);
});
