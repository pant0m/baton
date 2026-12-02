import { resolve } from "node:path";
import { expect, test } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { workspace, write } from "./support/work";

test("the production desktop renderer opens the document editor and autosaves through the bridge origin", async ({
  page,
}) => {
  test.skip(
    process.env.BATON_E2E_WEB_MODE === "development",
    "This smoke test exercises the production renderer artifact.",
  );
  const dist = resolve("apps/desktop/dist");
  // Serve the real Vite renderer on the authenticated test origin. API
  // requests still reach the test server. No Electron daemon is started.
  await page.route("**/assets/*", (r) =>
    r.fulfill({
      path: resolve(
        dist,
        "assets",
        new URL(r.request().url()).pathname.split("/").at(-1)!,
      ),
    }),
  );
  await page.route(
    (url) =>
      !url.pathname.startsWith("/assets/") && !url.pathname.startsWith("/api/"),
    (r) =>
      r.request().resourceType() === "document"
        ? r.fulfill({
            path: resolve(dist, "index.html"),
            contentType: "text/html",
          })
        : r.continue(),
  );
  const ws = await workspace(page);
  const response = await write(page, "POST", "/api/docs", ws.id, {
    title: "Desktop draft",
    content: "Opening text",
  });
  expect(response.ok()).toBe(true);
  const { id } = (await response.json()) as { id: string };
  const route = "/" + ws.slug + "/docs/" + id;
  await page.goto(route);
  const editor = page.getByRole("textbox", { name: t("docContentLabel") });
  await expect(editor).toHaveText("Opening text");
  await editor.click();
  await page.keyboard.press("End");
  await page.keyboard.insertText(" on desktop");
  await expect(page.getByText(t("docSaved"), { exact: true })).toBeVisible();
  const saved = await page.request.get("/api/docs/" + id, {
    headers: { "X-Workspace-ID": ws.id },
  });
  expect(await saved.json()).toMatchObject({
    revision: 2,
    content: "Opening text on desktop",
  });
});
