import { createServer } from "node:http";
import { once } from "node:events";
import { expect, test } from "@playwright/test";
import { paths } from "../packages/core/paths";
import { t } from "../packages/views/i18n";
import { workspace, write } from "./support/work";

test("a signed bot command becomes a personal draft and replies to the original chat after confirmation", async ({ page }) => {
  const replies: { chat_id: string; text: string }[] = [];
  const platform = createServer(async (request, response) => {
    const chunks: Buffer[] = [];
    for await (const chunk of request) chunks.push(Buffer.from(chunk));
    replies.push(JSON.parse(Buffer.concat(chunks).toString("utf8")));
    response.setHeader("Content-Type", "application/json");
    response.end(JSON.stringify({ ok: true }));
  });
  platform.listen(0, "127.0.0.1");
  await once(platform, "listening");
  try {
    const address = platform.address();
    if (!address || typeof address === "string") throw new Error("Missing fixture port");
    const ws = await workspace(page);
    const agent = await write(page, "POST", "/api/agents", ws.id, { name: "Message helper" });
    expect(agent.status()).toBe(201);
    const project = await write(page, "POST", "/api/projects", ws.id, { name: "Mobile" });
    expect(project.status()).toBe(201);
    const projectId = (await project.json()).id;
    const secret = "fixture-signature";
    const channel = await write(page, "PUT", `/api/agents/${(await agent.json()).id}/messaging-channels/telegram`, ws.id,
      { signing_secret: secret, base_url: `http://127.0.0.1:${address.port}/send` });
    expect(channel.status()).toBe(200);
    const webhook = (await channel.json()).webhook_url;
    const send = async (id: number, text: string) => {
      const result = await page.request.post(webhook, {
        headers: { "X-Telegram-Bot-Api-Secret-Token": secret },
        data: { update_id: id, message: { from: { id: 42 }, chat: { id: 42, type: "private" }, text } },
      });
      expect(result.status()).toBe(200);
      expect(await result.json()).toEqual({ ok: true });
      return replies.at(-1)!.text.split(/\s+/u).at(-1)!;
    };
    await page.goto(await send(1, "hello"));
    await page.getByRole("button", { name: t("imBindSubmit") }).click();
    await expect(page.getByText(t("imBindingDone"))).toBeVisible();

    const draftLink = await send(2, "/任务 Fix mobile sign-in\nKeyboard covers the button.");
    await page.goto(`/${ws.slug}/inbox`);
    const inboxItem = page.getByRole("listitem").filter({ hasText: "Fix mobile sign-in" });
    await expect(inboxItem.getByText(t("messageDraftInbox"))).toBeVisible();
    await expect(inboxItem.getByRole("link")).toHaveAttribute("href", new URL(draftLink).pathname);
    await page.goto(draftLink);
    const dialog = page.getByRole("dialog", { name: t("issueNew") });
    await expect(dialog.getByLabel(t("issueTitle"), { exact: true })).toHaveValue("Fix mobile sign-in");
    await expect(dialog.getByLabel(t("issueDescription"), { exact: true })).toHaveValue("Keyboard covers the button.");
    await dialog.getByLabel(t("issueTitle"), { exact: true }).fill("Keep sign-in visible");
    await dialog.getByLabel(t("projects"), { exact: true }).selectOption(projectId);
    const confirmed = page.waitForResponse(response => response.request().method() === "POST" && response.url().endsWith("/confirm"));
    await dialog.getByRole("button", { name: t("issueCreate"), exact: true }).click();
    const response = await confirmed;
    expect(response.status()).toBe(201);
    const issue = await response.json();
    expect(issue).toMatchObject({ title: "Keep sign-in visible", project_id: projectId });
    expect(replies.at(-1)).toEqual({ chat_id: "42", text: `${issue.identifier} Keep sign-in visible\n${new URL(draftLink).origin}/${ws.slug}/issues/${issue.identifier}` });
    await page.getByRole("link", { name: t("messageDraftOpenIssue") }).click();
    await expect(page.getByRole("heading", { name: "Keep sign-in visible", exact: true })).toBeVisible();
    const second = await send(3, "/issue Discard this draft");
    await page.goto(second);
    await page.getByRole("button", { name: t("messageDraftDiscard") }).click();
    await expect(page.getByText(t("messageDraftDiscarded"))).toBeVisible();

    await page.goto(paths.settingsProfile(ws.slug));
    const binding = page.getByRole("listitem").filter({ hasText: "Message helper" });
    await expect(binding.getByText("42")).toBeVisible();
    await binding.getByRole("button", { name: t("imUnbind") }).click();
    await expect(page.getByText(t("imBindingsNone"))).toBeVisible();
    expect(new URL(await send(4, "/issue After unlink")).searchParams.get("code")).toBeTruthy();
  } finally {
    const closed = once(platform, "close");
    platform.close();
    await closed;
  }
});
