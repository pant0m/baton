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
  const external = { type: "table", title: { "zh-CN": "外部结果", en: "External rows" }, source: { kind: "plugin_data", key: "rows" } };
  const manifest = {
    version: 1, pages: [
      { id: "overview", title: "Workspace report", mount: "workspace", rows: [
        [count, { type: "number", title: "External score", source: { kind: "plugin_data", key: "score" } }, { type: "gauge", needle: 3 }],
        [table], [external],
        [{ type: "bar", title: "By status", source: { kind: "issue_stats", group_by: "status" } }, { type: "trend", title: "Daily runs", source: { kind: "usage" } }],
        [{ type: "bar", title: "By assignee", source: { kind: "issue_stats", group_by: "assignee" } }, { type: "bar", title: "Long labels", source: { kind: "plugin_data", key: "bars" } }],
        [{ type: "text", markdown: "Report source: https://example.test/a/very/long/path/that/keeps/going/without/any/break/at/all/for/narrow/screens" }]] },
      { id: "project", title: { "zh-CN": "项目报告", en: "Project report" }, mount: "project", rows: [[count], [table]] },
    ]
  };
  await dialog.locator("input[type=file]").first().setInputFiles({ name: "baton-ui.json", mimeType: "application/json", buffer: Buffer.from(JSON.stringify(manifest)) });
  await expect(dialog.getByText(t("pluginImportLoadedFiles", { names: "baton-ui.json" }))).toBeVisible();
  await dialog.getByRole("button", { name: t("pluginPagesPreviewAction") }).click();
  // The preview and its warnings come into view next to the actions before the confirm button.
  const previewResult = dialog.getByRole("group", { name: t("pluginPagesPreviewResult") });
  await expect(previewResult).toBeFocused();
  await expect(previewResult.getByText(t("pluginPageWarningsTitle"))).toBeInViewport();
  const preview = dialog.getByRole("region", { name: t("pluginPreviewPages") });
  await expect(preview.getByText("Workspace report")).toBeVisible();
  await expect(preview.getByText("项目报告")).toBeVisible();
  await expect(preview).toContainText(t("pluginSourceStats"));
  await expect(preview).toContainText(t("pluginSourceData"));
  await expect(dialog.getByText(t("pluginWarningUnsupportedBlock", { field: "baton-ui.json.pages[0].rows[0][2]", value: "gauge" }))).toBeVisible();
  const installed = page.waitForResponse(res => new URL(res.url()).pathname === "/api/plugins" && res.request().method() === "POST");
  await dialog.getByRole("button", { name: t("pluginImportConfirmPages") }).click();
  const install = await installed;
  expect(install.status()).toBe(201);
  const pluginId: string = (await install.json()).id;
  await page.goto(`/${owner.slug}/issues`);
  const entry = extensions.getByRole("link", { name: "Workspace report" });
  await expect(entry).toBeVisible();
  // The icon and the label share one line, like the workspace entries above.
  const [icon, label] = await Promise.all([entry.locator("svg").boundingBox(), entry.getByText("Workspace report").boundingBox()]);
  expect(Math.abs((icon!.y + icon!.height / 2) - (label!.y + label!.height / 2))).toBeLessThan(4);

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
  const agentName = "Report-writer-with-an-unbroken-name-for-narrow-screens";
  const agent = await write(page, "POST", "/api/agents", owner.id, { name: agentName, runtime_id: runtime.id });
  const agentId: string = (await agent.json()).id;
  expect((await write(page, "PUT", `/api/agents/${agentId}/plugins/${pluginId}`, owner.id, { enabled: true })).ok()).toBe(true);
  expect((await write(page, "POST", "/api/issues", owner.id, { title: "Insight sample inside", project_id: projectId, assignee: { type: "agent", id: agentId } })).status()).toBe(201);
  expect((await write(page, "POST", "/api/issues", owner.id, { title: "Insight sample outside" })).status()).toBe(201);
  const claim = await page.request.post("/api/daemon/runs/claim", { headers, data: { runtime_id: runtime.id, generation: runtime.generation } });
  expect(claim.status()).toBe(200);
  const runToken: string = (await claim.json()).run_token;
  const runHeaders = { Authorization: `Bearer ${runToken}` };
  const result = await page.request.put(`/api/plugins/${pluginId}/data/score`, { headers: runHeaders, data: { value: { value: 17 } } });
  expect(result.status()).toBe(204);
  const rowsData = '{"value":[{"zeta":"last letter","alpha":"first letter"}]}';
  expect((await page.request.put(`/api/plugins/${pluginId}/data/rows`, { headers: { ...runHeaders, "Content-Type": "application/json" }, data: rowsData })).status()).toBe(204);
  expect((await page.request.put(`/api/plugins/${pluginId}/data/stale`, { headers: runHeaders, data: { value: { value: 1 } } })).status()).toBe(204);
  const bars = [{ label: "A-property-value-without-any-break-that-is-wider-than-a-phone-screen-and-then-some", value: 3 }, { label: "Short", value: 1 }];
  expect((await page.request.put(`/api/plugins/${pluginId}/data/bars`, { headers: runHeaders, data: { value: bars } })).status()).toBe(204);
  // A project sent in the body would otherwise be ignored and the workspace key deleted.
  const misplaced = await page.request.delete(`/api/plugins/${pluginId}/data/stale`, { headers: runHeaders, data: { project_id: projectId } });
  expect(misplaced.status()).toBe(400);
  expect((await misplaced.json()).error.field).toBe("project_id");
  expect((await page.request.delete(`/api/plugins/${pluginId}/data/stale`, { headers: runHeaders })).status()).toBe(204);
  const stale = await page.request.get(`/api/plugins/${pluginId}/data/stale`, { headers: { "X-Workspace-ID": owner.id } });
  expect(await stale.json()).toEqual({ value: null });

  await extensions.getByRole("link", { name: "Workspace report" }).click();
  const route = `/${owner.slug}/x/${pluginId}/overview`;
  await expect(page).toHaveURL(route);
  await expect(page.getByRole("heading", { name: "Matching issues" }).locator("..")).toContainText("2");
  await expect(page.getByRole("heading", { name: "External score" }).locator("..")).toContainText("17");
  await expect(page.getByText(t("pluginBlockUnsupported"))).toBeVisible();
  await expect(page).toHaveTitle(`Workspace report | ${t("appName")}`);
  const externalRows = page.getByRole("table", { name: "外部结果" });
  await expect(externalRows.getByRole("columnheader")).toHaveText(["zeta", "alpha"]);
  const rows = page.getByRole("table", { name: "Issue rows" });
  await expect(rows.getByText("Insight sample outside")).toBeVisible();
  await expect(rows.getByText("Insight sample inside")).toBeVisible();
  await expect(page.getByRole("group", { name: "Long labels" }).getByText(bars[0]!.label, { exact: true }).last()).toHaveAttribute("title", bars[0]!.label);
  await expect(page.getByRole("group", { name: "By assignee" })).toContainText(agentName);
  await page.setViewportSize({ width: 390, height: 844 });
  await expect.poll(() => page.evaluate(() => {
    const wide = [...document.querySelectorAll("body *")].filter(element => element.getBoundingClientRect().right > innerWidth + 0.5)
      .filter(element => !element.closest("[data-plugin-table-scroll], [aria-hidden=true], .sr-only, dialog:not([open])"));
    return [document.documentElement.scrollWidth, ...wide.slice(0, 3).map(element => `${element.tagName}.${element.className}`)];
  })).toEqual([390]);
  await page.setViewportSize({ width: 1280, height: 800 });
  await page.goto(`/${owner.slug}/projects/${projectId}`);
  await page.getByRole("tab", { name: "项目报告" }).click();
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
    await expect(guestPage.getByRole("tab", { name: "项目报告" })).toHaveCount(0);
    await expect(guestPage.getByRole("group", { name: t("pluginExtensions") })).toHaveCount(0);
    expect((await guestPage.request.get("/api/plugins/pages", { headers: { "X-Workspace-ID": owner.id } })).status()).toBe(403);
    await guestPage.goto(route);
    await expect(guestPage).toHaveURL(`/${owner.slug}/issues`);
  } finally {
    await context.close();
  }
  await page.goto(`/${owner.slug}/settings/plugins`);
  await page.getByRole("button", { name: t("pluginPagesEditNamed", { name: "issue-report" }) }).click();
  const editor = page.getByRole("dialog", { name: t("pluginPagesEditTitle", { name: "issue-report" }) });
  await expect(editor.getByLabel(t("pluginPagesManifestLabel"), { exact: true })).toHaveValue(JSON.stringify(manifest));
  const renamed = { ...manifest, pages: [{ ...manifest.pages[0], title: "Renamed report" }, manifest.pages[1]] };
  await editor.getByLabel(t("pluginPagesManifestLabel"), { exact: true }).fill(JSON.stringify(renamed));
  await editor.getByRole("button", { name: t("pluginPagesPreviewAction") }).click();
  await expect(editor.getByText("Renamed report")).toBeVisible();
  await editor.getByRole("button", { name: t("pluginPagesReplaceAction") }).click();
  await expect(editor).toHaveCount(0);
  await page.goto(route);
  await expect(extensions.getByRole("link", { name: "Renamed report" })).toBeVisible();
  await expect(page.getByRole("heading", { name: "External score" }).locator("..")).toContainText("17");

  expect((await write(page, "PATCH", `/api/plugins/${pluginId}`, owner.id, { enabled: false })).status()).toBe(200);
  await page.goto(route);
  await expect(page.getByText(t("pluginPageUnavailable"))).toBeVisible();
  await expect(extensions).toHaveCount(0);
  await page.goto(`/${owner.slug}/projects/${projectId}?tab=x/${pluginId}/project`);
  await expect(page.getByText(t("pluginPageUnavailable"))).toBeVisible();
  await expect(page.getByRole("tab", { name: "项目报告" })).toHaveCount(0);
});
