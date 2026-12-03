import { readFileSync, readdirSync, statSync } from "node:fs";
import { join } from "node:path";
import { runInNewContext } from "node:vm";
import { test, expect } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { workspace, write } from "./support/work";

test("solo documents open without a live socket or provider chunk and shared routes stay within phase 2 sizes", async ({
  page,
}) => {
  test.skip(
    process.env.BATON_E2E_WEB_MODE === "development",
    "Uses production route manifests",
  );
  const root = "apps/web/.next";
  const folder = join(root, "static/chunks");
  const providerChunks = readdirSync(folder).filter(
    (file) =>
      file.endsWith(".js") &&
      readFileSync(join(folder, file), "utf8").includes(
        "Failed to get token during sendToken",
      ),
  );
  expect(providerChunks).toHaveLength(1);
  const boot: string[] = JSON.parse(
    readFileSync(join(root, "build-manifest.json"), "utf8"),
  ).rootMainFiles;
  for (const route of ["inbox", "issues", "chats"]) {
    const context: {
      __RSC_MANIFEST: Record<
        string,
        { clientModules: Record<string, { chunks: string[] }> }
      >;
    } = { __RSC_MANIFEST: {} };
    runInNewContext(
      readFileSync(
        join(
          root,
          "server/app/[slug]",
          route,
          "page_client-reference-manifest.js",
        ),
        "utf8",
      ),
      context,
    );
    const modules = Object.values(context.__RSC_MANIFEST)[0]!.clientModules;
    const files = new Set(
      [...boot, ...Object.values(modules).flatMap((m) => m.chunks)]
        .filter((f) => f.endsWith(".js"))
        .map((f) => f.replace(/^\/_next\//, "")),
    );
    const bytes = [...files].reduce(
      (n, f) => n + statSync(join(root, f)).size,
      0,
    );
    // Sum of unique initial JS assets recorded for 5e4c592 in the phase 2 verification, plus 1% for
    // ordinary feature code. Pulling the document provider into these routes adds far more than that.
    expect(bytes, route).toBeLessThanOrEqual(Math.round(2632244 * 1.01));
    expect(files.has("static/chunks/" + providerChunks[0])).toBe(false);
  }
  const requests: string[] = [];
  page.on("request", (r) => requests.push(r.url()));
  page.on("websocket", (s) => requests.push(s.url()));
  const ws = await workspace(page);
  const doc = await write(page, "POST", "/api/docs", ws.id, {
    title: "Solo",
    content: "Body",
  });
  const grant = page.waitForResponse((r) => r.url().endsWith("/collab-ticket"));
  await page.goto("/" + ws.slug + "/docs/" + (await doc.json()).id);
  expect(await (await grant).json()).toEqual({ enabled: false });
  await expect(
    page.getByRole("textbox", { name: t("docContentLabel") }),
  ).toHaveText("Body");
  await expect(page.getByText(t("docLive"), { exact: true })).toBeHidden();
  expect(
    requests.some(
      (url) =>
        url.endsWith("/api/collab") ||
        providerChunks.some((file) => url.includes(file)),
    ),
  ).toBe(false);
});
