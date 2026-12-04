import { expect, test } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { account, signUp } from "./support/browser";
import { withDaemon } from "./support/daemon";
import { observeRealtime } from "./support/realtime";
import { workspace, write } from "./support/work";

test("issue detail supports emoji reactions, reverse duplicates, subscriber management, and descendant runs dialog", async ({
  page,
  browser,
  baseURL,
}) => {
  const owner = await workspace(page);

  // 1. Invite a second workspace member so we can test managing other subscribers and read-only view.
  const teammate = account();
  const invRes = await write(page, "POST", "/api/workspace/invites", owner.id, {
    email: teammate.email,
    role: "member",
  });
  expect(invRes.status()).toBe(201);
  const invPayload = (await invRes.json()) as { invite_url: string };
  const invitePath = new URL(invPayload.invite_url).pathname;

  const memberContext = await browser.newContext({ baseURL });
  const memberPage = await memberContext.newPage();
  try {
    await signUp(memberPage, teammate);
    await memberPage.goto(invitePath);
    await memberPage.getByRole("button", { name: t("inviteJoinWorkspace"), exact: true }).click();
    await expect(memberPage).toHaveURL(new RegExp(`/${owner.slug}/`));

    // 2. Create canonical issue + duplicate pointing to it, plus a child sub-issue with a fake CLI run.
    const canonRes = await write(page, "POST", "/api/issues", owner.id, {
      title: "Canonical parent epic",
      description: "Primary task body",
      status_key: "in_progress",
    });
    expect(canonRes.status()).toBe(201);
    const canonical = (await canonRes.json()) as { id: string; identifier: string };

    const dupRes = await write(page, "POST", "/api/issues", owner.id, {
      title: "Duplicate bug report",
      status_key: "todo",
    });
    expect(dupRes.status()).toBe(201);
    const duplicate = (await dupRes.json()) as { id: string; identifier: string };
    const markRes = await write(page, "POST", `/api/issues/${duplicate.id}/duplicate`, owner.id, {
      duplicate_of: canonical.identifier,
    });
    expect(markRes.status()).toBe(200);

    await withDaemon(page, owner.id, async daemon => {
      const agentRes = await write(page, "POST", "/api/agents", owner.id, {
        name: "Descendant Runner",
        runtime_id: daemon.runtimeId,
      });
      expect(agentRes.status()).toBe(201);
      const agent = (await agentRes.json()) as { id: string };

      const childRes = await write(page, "POST", "/api/issues", owner.id, {
        title: "[e2e:usage] Child subtask run",
        parent_id: canonical.id,
        status_key: "todo",
        assignee: { type: "agent", id: agent.id },
      });
      expect(childRes.status()).toBe(201);
      const child = (await childRes.json()) as { id: string; identifier: string };

      const socket = await observeRealtime(page);
      await page.goto(`/${owner.slug}/issues/${canonical.identifier}`);
      await socket.connected();

      // 3. Reverse duplicate shows in both banner and relations with link to duplicate issue.
      const revBanner = page.getByTestId("issue-reverse-duplicates-banner");
      await expect(revBanner).toBeVisible();
      await expect(revBanner.getByRole("link", { name: new RegExp(duplicate.identifier) })).toHaveAttribute(
        "href",
        `/${owner.slug}/issues/${duplicate.identifier}`,
      );
      await expect(revBanner.getByText("Duplicate bug report")).toBeVisible();

      const relations = page.getByRole("region", { name: t("issueRelations"), exact: true });
      await expect(relations.getByText("Duplicate bug report")).toBeVisible();

      // 4. Issue emoji reaction picker adds 👍 and persists on reload.
      const reactionBar = page.getByTestId("issue-reactions");
      await reactionBar.getByRole("button", { name: t("issueAddReaction"), exact: true }).click();
      await reactionBar.getByRole("button", { name: t("issueReactionToggle", { emoji: "👍" }), exact: true }).click();
      const thumbsChip = reactionBar.getByRole("button", { name: t("issueReactionToggle", { emoji: "👍" }), exact: true });
      await expect(thumbsChip).toHaveAttribute("aria-pressed", "true");
      await expect(thumbsChip).toContainText("1");

      // 5. Owner opens subscriber popover, searches teammate, and subscribes them.
      const teammateName = teammate.email.split("@")[0]!;
      await page.getByRole("button", { name: t("issueSubscribersList", { count: 1 }), exact: true }).click();
      const subPopover = page.getByRole("region", { name: t("issueSubscribersHeading"), exact: true });
      await subPopover.getByRole("textbox", { name: t("issueSubscribersSearch"), exact: true }).fill(teammateName);
      const memberCheckbox = subPopover.getByRole("checkbox", { name: new RegExp(teammateName) });
      await expect(memberCheckbox).not.toBeChecked();
      await memberCheckbox.click();
      await expect(memberCheckbox).toBeChecked();
      await page.keyboard.press("Escape");
      await expect(page.getByRole("button", { name: t("issueSubscribersList", { count: 2 }), exact: true })).toBeVisible();

      // Non-assignee regular member sees the subscriber list read-only (no search box / checkboxes).
      await memberPage.goto(`/${owner.slug}/issues/${canonical.identifier}`);
      await memberPage.getByRole("button", { name: t("issueSubscribersList", { count: 2 }), exact: true }).click();
      const memberPopover = memberPage.getByRole("region", { name: t("issueSubscribersHeading"), exact: true });
      await expect(memberPopover.getByText(teammateName)).toBeVisible();
      await expect(memberPopover.getByRole("textbox", { name: t("issueSubscribersSearch"), exact: true })).toHaveCount(0);
      await expect(memberPopover.getByRole("checkbox")).toHaveCount(0);

      // 6. Wait for child fake CLI run to complete, then toggle "Include sub-issues" and open Runs & cost dialog.
      const logs = page.getByRole("region", { name: t("runLogs"), exact: true });
      await expect(logs.getByText(t("issueRunListEmpty"), { exact: true })).toBeVisible();
      await logs.getByRole("checkbox", { name: t("issueRunsIncludeDescendants"), exact: true }).click();
      await expect(logs.getByText(child.identifier, { exact: true })).toBeVisible();
      await expect(logs.getByText(t("runCompleted"), { exact: true })).toBeVisible();

      await logs.getByRole("button", { name: t("issueRunsDialogOpen"), exact: true }).click();
      const runsDialog = page.getByRole("dialog", { name: t("issueRunsDialogTitle", { identifier: canonical.identifier }), exact: true });
      await expect(runsDialog).toBeVisible();
      await expect(runsDialog.getByRole("link", { name: child.identifier, exact: true })).toBeVisible();
      await expect(runsDialog.getByText("$0.0012").first()).toBeVisible();
      await expect(runsDialog.getByRole("group", { name: t("issueRunsChartTitle"), exact: true })).toBeVisible();
    });
  } finally {
    await memberContext.close();
  }
});
