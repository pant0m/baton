import { expect, test, type Page, type Request } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { joinAsMember } from "./support/member";
import { webUrl } from "./support/ports";
import { chooseIssueProperty, column, startDrag, workspace, write } from "./support/work";

async function reviewProject(page: Page, workspaceId: string, reviewerId: string, beforeReview = ["todo", "in_progress"]) {
  const flow = await write(page, "POST", "/api/workflows", workspaceId, {
    name: "Release acceptance",
    steps: [
      ...beforeReview.map(statusKey => ({ status_key: statusKey })),
      { status_key: "in_review", handler: { type: "member", id: reviewerId }, requires_review: true,
        instructions: "Recalculate severe errors.", next_status_key: "done", back_status_key: beforeReview.at(-1) },
      { status_key: "done" },
      { status_key: "cancelled" },
    ],
  });
  expect(flow.status()).toBe(201);
  const { id: workflowId } = await flow.json() as { id: string };
  const project = await write(page, "POST", "/api/projects", workspaceId, { name: "Release" });
  expect(project.status()).toBe(201);
  const { id } = await project.json() as { id: string };
  expect((await write(page, "PUT", `/api/projects/${id}/workflow`, workspaceId, { workflow_id: workflowId })).ok()).toBeTruthy();
  return id;
}

async function privateDraft(page: Page, workspaceId: string, body: string) {
  const agent = await write(page, "POST", "/api/agents", workspaceId, { name: "Private planner" });
  const { id: agentId } = await agent.json() as { id: string };
  const created = await write(page, "POST", "/api/chats", workspaceId, { agent_id: agentId, title: "Private planning" });
  const { chat } = await created.json() as { chat: { id: string } };
  const sent = await write(page, "POST", `/api/chats/${chat.id}/messages`, workspaceId, { body });
  expect(sent.ok()).toBeTruthy();
  const { message } = await sent.json() as { message: { id: string } };
  return { chatId: chat.id, messageId: message.id, path: `/api/chats/${chat.id}/messages/${message.id}/issue` };
}

test("recovers the real issue after losing the private publication response and opens it by its number", async ({
  page,
}) => {
  const ws = await workspace(page);
  const agentResponse = await write(page, "POST", "/api/agents", ws.id, { name: "Offline planner" });
  expect(agentResponse.status()).toBe(201);
  const agent = (await agentResponse.json()) as { id: string };
  const chatResponse = await write(page, "POST", "/api/chats", ws.id, { agent_id: agent.id, title: "Release request" });
  expect(chatResponse.status()).toBe(201);
  const { chat } = (await chatResponse.json()) as { chat: { id: string } };
  const sent = await write(page, "POST", `/api/chats/${chat.id}/messages`, ws.id, {
    body: "请把发布条件建为任务「审核灰度发布」",
  });
  expect(sent.ok()).toBeTruthy();
  await page.goto(`/${ws.slug}/chats/${chat.id}`);
  await page.getByRole("button", { name: t("chatIssueSuggested") }).click();
  const dialog = page.getByRole("dialog", { name: t("issueNew") });
  await expect(dialog.getByLabel(t("issueTitle"), { exact: true })).toHaveValue("审核灰度发布");
  await dialog.getByLabel(t("issueDescription"), { exact: true }).fill("Publish only the acceptance conditions.");
  await page.route("**/messages/*/issue", async (route) => {
    if (route.request().method() !== "POST") {
      await route.continue();
      return;
    }
    const response = await route.fetch();
    expect(response.ok()).toBeTruthy();
    await route.abort("failed");
  });
  await dialog.getByRole("button", { name: t("issueCreate"), exact: true }).click();
  const receipt = page.getByRole("link", { name: /审核灰度发布/u });
  await expect(receipt).toBeVisible();
  const identifier = (await receipt.innerText()).split(" · ")[0]!;
  await page.reload();
  await expect(receipt).toContainText(identifier);
  await receipt.click();
  await expect(page).toHaveURL(`/${ws.slug}/issues/${identifier}`);
  await expect(page.getByText("Publish only the acceptance conditions.")).toBeVisible();
  const lookup = await page.request.get(`/api/issues?q=${identifier.toLowerCase()}`, {
    headers: { "X-Workspace-ID": ws.id },
  });
  const { issues } = (await lookup.json()) as { issues: { identifier: string; title: string }[] };
  expect(issues.map((i) => i.identifier)).toEqual([identifier]);
});

test("a private draft survives switching surfaces and current-page context is removable", async ({ page }) => {
  const ws = await workspace(page);
  const parent = await write(page, "POST", "/api/issues", ws.id, { title: "Gray release" });
  const { identifier } = (await parent.json()) as { identifier: string };
  const project = await write(page, "POST", "/api/projects", ws.id, { name: "Release planning" });
  expect(project.status()).toBe(201);
  const { id: projectId } = (await project.json()) as { id: string };
  const agent = await write(page, "POST", "/api/agents", ws.id, { name: "Private planner" });
  const { id: agentId } = (await agent.json()) as { id: string };
  const chat = await write(page, "POST", "/api/chats", ws.id, { agent_id: agentId, title: "Private draft" });
  const {
    chat: { id },
  } = (await chat.json()) as { chat: { id: string } };
  await write(page, "POST", `/api/chats/${id}/messages`, ws.id, { body: "Release note with private context." });
  await page.goto(`/${ws.slug}/projects/${projectId}`);
  await expect(page.getByRole("heading", { name: "Release planning", exact: true })).toBeVisible();
  const detail = `/${ws.slug}/issues/${identifier}`;
  await page.goto(detail);
  await page.getByRole("region", { name: t("shellBarLabel") }).getByRole("button", { name: t("quickChatNew"), exact: true }).click();
  const drawer = page.getByRole("region", { name: t("quickChatTitle") });
  await drawer.getByRole("combobox", { name: t("quickChatSwitchLabel"), exact: true }).click();
  await drawer.getByRole("option", { name: /^Private draft/u }).click();
  const editor = drawer.getByLabel(t("chatComposerLabel"), { exact: true });
  await editor.fill("@");
  const picker = drawer.getByRole("listbox", { name: t("mentionActors") });
  await expect(picker.getByText("当前页", { exact: true })).toBeVisible();
  await expect(picker.getByText("最近访问", { exact: true })).toBeVisible();
  await expect(picker.getByRole("option").nth(0)).toContainText("Gray release");
  await expect(picker.getByRole("option").nth(1)).toContainText("Release planning");
  await editor.fill("Please check this task.");
  await drawer.getByRole("button", { name: `把当前页加为上下文：${identifier} Gray release` }).click();
  await expect(editor).toHaveValue("Please check this task.");
  await drawer.getByRole("button", { name: "移除当前页上下文" }).click();
  await drawer.getByRole("button", { name: `把当前页加为上下文：${identifier} Gray release` }).click();
  await expect(drawer.getByRole("button", { name: "移除当前页上下文" })).toBeVisible();
  await drawer.getByRole("button", { name: t("chatIssueCreate") }).click();
  const dialog = page.getByRole("dialog", { name: t("issueNew") });
  await dialog.getByLabel(t("issueTitle"), { exact: true }).fill("Public release note");
  await dialog.getByLabel(t("issueDescription"), { exact: true }).fill("Only the edited public excerpt.");
  await dialog.getByRole("button", { name: t("cancel"), exact: true }).click();
  await drawer.getByRole("link", { name: t("quickChatOpenFull") }).click();
  await expect(page).toHaveURL(`/${ws.slug}/chats/${id}`);
  await expect(page.getByRole("button", { name: "移除当前页上下文" })).toHaveCount(0);
  await page.reload();
  await page.getByRole("button", { name: t("chatIssueCreate") }).click();
  await expect(dialog.getByLabel(t("issueDescription"), { exact: true })).toHaveValue(
    "Only the edited public excerpt.",
  );
  await dialog.getByRole("button", { name: t("issueCreate"), exact: true }).click();
  const receipt = page.getByRole("link", { name: /Public release note/u });
  await expect(receipt).toBeVisible();
  const receiptText = await receipt.innerText();
  await page.goto(detail);
  await page.getByRole("region", { name: t("shellBarLabel") }).getByRole("button", { name: t("quickChatNew"), exact: true }).click();
  await drawer.getByRole("combobox", { name: t("quickChatSwitchLabel"), exact: true }).click();
  await drawer.getByRole("option", { name: /^Private draft/u }).click();
  await expect(drawer.getByRole("link", { name: receiptText })).toBeVisible();
});

test("a second member receives a frozen delivery, returns it and approves the revised round", async ({
  page,
  browser,
}) => {
  const ws = await workspace(page);
  const other = await browser.newContext({ baseURL: webUrl });
  try {
    const reviewerPage = await other.newPage();
    const reviewer = await joinAsMember(reviewerPage, ws);
    const projectId = await reviewProject(page, ws.id, reviewer.id);
    const created = await write(page, "POST", "/api/issues", ws.id, {
      title: "Gray release",
      project_id: projectId,
      status_key: "in_progress",
      acceptance_criteria: "0.8%",
    });
    expect(created.status()).toBe(201);
    const { identifier } = (await created.json()) as { identifier: string };
    const detail = `/${ws.slug}/issues/${identifier}`;
    await page.goto(detail);
    const ownerPanel = page.getByRole("region", { name: t("reviewTitle") });
    await ownerPanel.getByRole("button", { name: t("reviewTitle"), exact: true }).click();
    await ownerPanel.getByLabel(t("reviewDelivery")).fill("1.0% severe errors. Hold.");
    await ownerPanel.getByRole("button", { name: t("reviewSubmit"), exact: true }).click();
    await expect(ownerPanel.getByText(t("reviewPending"), { exact: false }).first()).toBeVisible();
    await ownerPanel.getByLabel(t("reviewTaskCriteria")).fill("1.2%");
    await ownerPanel.getByRole("button", { name: t("reviewSaveCriteria") }).click();
    await reviewerPage.goto(`/${ws.slug}/reviews`);
    await expect(reviewerPage.getByText(identifier, { exact: true })).toBeVisible();
    await reviewerPage.getByRole("link", { name: "Gray release" }).click();
    let panel = reviewerPage.getByRole("region", { name: t("reviewTitle") });
    await expect(panel.getByText(t("issueReviewAssignedToYou"), { exact: true })).toBeVisible();
    await panel.getByRole("button", { name: t("reviewTitle"), exact: true }).click();
    await expect(panel.getByText("0.8%", { exact: true })).toBeVisible();
    await panel.getByLabel(t("reviewReason")).fill("Explain uncertainty.");
    await panel.getByRole("button", { name: t("reviewReturn"), exact: true }).click();
    await expect(panel.getByText(/第 1 轮 · 已退回/u)).toBeVisible();
    await page.reload();
    await chooseIssueProperty(page, "issueStatus", t("statusInReview"));
    const submit = page.getByRole("dialog", { name: t("reviewSubmit") });
    await expect(submit.getByRole("button", { name: t("reviewSubmit") })).toBeDisabled();
    await submit.getByLabel(t("reviewDelivery")).fill("Cause unknown. Recomputed against 1.2%.");
    await submit.getByRole("button", { name: t("reviewSubmit"), exact: true }).click();
    await expect(submit).toBeHidden();
    await reviewerPage.reload();
    panel = reviewerPage.getByRole("region", { name: t("reviewTitle") });
    await panel.getByRole("button", { name: t("reviewTitle"), exact: true }).click();
    await expect(panel.getByText(/第 2 轮 · 待审核/u)).toBeVisible();
    await expect(panel.getByRole("paragraph").filter({ hasText: /^1\.2%$/u })).toBeVisible();
    await panel.getByRole("button", { name: t("reviewApprove"), exact: true }).click();
    await expect(panel.getByText(/第 2 轮 · 已通过/u)).toBeVisible();
    const prior = panel.locator("details").filter({ hasText: /第 1 轮 · 已退回/u });
    await expect(prior).not.toHaveAttribute("open", "");
    await reviewerPage.getByRole("link", { name: /第 1 轮 · 已退回/u }).click();
    await expect(prior.getByText("1.0% severe errors. Hold.", { exact: true })).toBeVisible();
    await reviewerPage.goto(`/${ws.slug}/reviews`);
    await expect(reviewerPage.getByText(t("reviewEmpty"))).toBeVisible();
  } finally {
    await other.close();
  }
});

test("the designated reviewer can return and approve a live delivery in the chief chat", async ({ page, browser }) => {
  test.setTimeout(60_000);
  const ws = await workspace(page);
  const headers = { "X-Workspace-ID": ws.id };
  const other = await browser.newContext({ baseURL: webUrl });
  try {
    const chatPage = await other.newPage();
    const reviewer = await joinAsMember(chatPage, ws);
    const projectId = await reviewProject(page, ws.id, reviewer.id);
    const created = await write(page, "POST", "/api/issues", ws.id, {
      title: "Coffee shop opening", project_id: projectId, status_key: "in_progress",
    });
    expect(created.status()).toBe(201);
    const issue = await created.json() as { id: string; identifier: string };
    const issuePath = `/api/issues/${issue.id}`;
    const tokenResponse = await write(page, "POST", "/api/tokens", ws.id, { name: "chat-review-runtime" });
    expect(tokenResponse.status()).toBe(201);
    const { token } = await tokenResponse.json() as { token: string };
    const daemonHeaders = { ...headers, Authorization: `Bearer ${token}` };
    const register = await page.request.post("/api/daemon/register", {
      headers: daemonHeaders,
      data: {
        machine_id: "chat-review-test", machine_name: "Test", boot_id: crypto.randomUUID(),
        daemon_secret: crypto.randomUUID(), runtimes: [{ cli_kind: "codex", cli_version: "1", max_concurrency: 1 }],
      },
    });
    expect(register.status()).toBe(200);
    const { runtimes: [runtime] } = await register.json() as { runtimes: { id: string; generation: number }[] };
    if (!runtime) throw new Error("Test runtime missing from registration");
    const { agents } = await (await page.request.get("/api/agents", { headers })).json() as {
      agents: { id: string; is_chief_of_staff: boolean }[];
    };
    const chief = agents.find(agent => agent.is_chief_of_staff)!;
    expect((await write(page, "PATCH", `/api/agents/${chief.id}`, ws.id, { runtime_id: runtime.id })).ok()).toBe(true);
    const createChat = await write(chatPage, "POST", "/api/chats", ws.id, {
      agent_id: chief.id, title: "Review in chat", visibility: "workspace",
    });
    expect(createChat.status()).toBe(201);
    const { chat } = await createChat.json() as { chat: { id: string } };
    const chatPath = `/${ws.slug}/chats/${chat.id}`;
    expect((await write(chatPage, "POST", `/api/chats/${chat.id}/messages`, ws.id, { body: "Please relay this delivery." })).ok()).toBe(true);
    const daemon = { runtime_id: runtime.id, generation: runtime.generation };
    const claim = await page.request.post("/api/daemon/runs/claim", { headers: daemonHeaders, data: daemon });
    expect(claim.status()).toBe(200);
    const { run, run_token: chiefToken } = await claim.json() as { run: { id: string }; run_token: string };
    expect((await page.request.post(`/api/daemon/runs/${run.id}/start`, { headers: daemonHeaders, data: daemon })).ok()).toBe(true);
    const wakeupSummary = "等待验收咖啡店开业宣传语";
    const scheduled = await page.request.post(`/api/chats/${chat.id}/wakeups`, {
      headers: { ...headers, Authorization: `Bearer ${chiefToken}` },
      data: { summary: wakeupSummary, prompt: "Report the decision", mode: "repeat",
        condition: { type: "review_decided", issue: issue.identifier } },
    });
    expect(scheduled.status()).toBe(201);
    const wakeup = await scheduled.json() as { id: string; fire_at: string };
    const finished = await page.request.post(`/api/daemon/runs/${run.id}/finish`, {
      headers: daemonHeaders,
      data: { ...daemon, outcome: "completed", final_text: `已交办 [${issue.identifier} 咖啡店开业宣传语](mention://issue/${issue.id})。` },
    });
    expect(finished.ok()).toBe(true);
    await chatPage.goto(chatPath);
    await expect(chatPage.getByText("已交办", { exact: false })).toBeVisible();
    const waiting = chatPage.getByRole("region", { name: t("chatWakeupsBannerLabel") });
    await expect(waiting.getByText(wakeupSummary)).toBeVisible();
    await expect(waiting.getByText("等待汇报", { exact: true })).toBeVisible();
    const expiry = waiting.locator("time");
    await expect(expiry).toHaveText(/24 小时后到期/u);
    await expect(expiry).toHaveAttribute("title", /\d/u);
    await expect(expiry).toHaveAttribute("datetime", wakeup.fire_at);
    const card = chatPage.getByRole("region", { name: t("reviewTitle") });
    await expect(card).toHaveCount(0);

    const csrf = (await page.context().cookies()).find(cookie => cookie.name === "baton_csrf")!.value;
    const upload = await page.request.post("/api/attachments", {
      headers: { ...headers, "X-CSRF-Token": csrf },
      multipart: { file: { name: "slogan.txt", mimeType: "text/plain", buffer: Buffer.from("Free coffee today") } },
    });
    expect(upload.status()).toBe(201);
    const attachment = await upload.json() as { id: string };
    const delivery = await write(page, "POST", issuePath + "/comments", ws.id, {
      body: "新店开张，来喝杯咖啡吧！", attachment_ids: [attachment.id],
    });
    expect(delivery.status()).toBe(201);
    const { comment } = await delivery.json() as { comment: { id: string } };
    expect((await write(page, "PATCH", issuePath, ws.id, { status_key: "in_review", review_comment_id: comment.id })).ok()).toBe(true);
    await expect(card.getByText(t("reviewVersion", { round: 1 }))).toBeVisible();
    await expect(card.getByText("新店开张，来喝杯咖啡吧！")).toBeVisible();
    await expect(card.getByRole("link", { name: /slogan\.txt/u })).toBeVisible();

    const otherQueue = page.waitForResponse(response => new URL(response.url()).pathname === "/api/reviews/mine");
    await page.goto(chatPath);
    await expect(page.getByText("已交办", { exact: false })).toBeVisible();
    expect((await otherQueue).ok()).toBe(true);
    await expect(page.getByRole("region", { name: t("reviewTitle") })).toHaveCount(0);
    await card.getByRole("button", { name: t("reviewReturn"), exact: true }).click();
    await card.getByRole("textbox", { name: t("reviewReason") }).fill("宣传语必须包含开业。");
    await card.getByRole("button", { name: t("reviewReturn"), exact: true }).click();
    await expect(card).toHaveCount(0);
    async function finishWakeup(reply: string, final = false) {
      let bundle: { run: { id: string; wakeup_id: string }; run_token: string } | undefined;
      await expect.poll(async () => {
        const next = await page.request.post("/api/daemon/runs/claim", { headers: daemonHeaders, data: daemon });
        if (next.status() === 200) bundle = await next.json() as typeof bundle;
        return next.status();
      }, { timeout: 16_000 }).toBe(200);
      expect(bundle?.run.wakeup_id).toBe(wakeup.id);
      expect((await page.request.post(`/api/daemon/runs/${bundle!.run.id}/start`, { headers: daemonHeaders, data: daemon })).ok()).toBe(true);
      if (final) {
        const cancelled = await page.request.patch(`/api/wakeups/${wakeup.id}`, {
          headers: { ...headers, Authorization: `Bearer ${bundle!.run_token}` },
          data: { status: "cancelled" },
        });
        expect(cancelled.ok()).toBe(true);
      }
      const result = await page.request.post(`/api/daemon/runs/${bundle!.run.id}/finish`, {
        headers: daemonHeaders, data: { ...daemon, outcome: "completed", final_text: reply },
      });
      expect(result.ok()).toBe(true);
      await expect(chatPage.getByText(reply, { exact: true })).toBeVisible();
    }
    await finishWakeup("已退回修改。");
    expect((await write(page, "PATCH", issuePath, ws.id, {
      status_key: "in_review", review_summary: "开业啦，来喝杯咖啡吧！",
    })).ok()).toBe(true);
    await expect(card.getByText(t("reviewVersion", { round: 2 }))).toBeVisible();
    await expect(card.getByText("开业啦，来喝杯咖啡吧！")).toBeVisible();
    await card.getByRole("button", { name: t("reviewApprove"), exact: true }).click();
    await expect(card).toHaveCount(0);
    await expect(chatPage).toHaveURL(chatPath);
    expect(await (await page.request.get(issuePath, { headers })).json()).toMatchObject({ status_key: "done" });
    await finishWakeup("已通过验收，任务已完成。", true);
    await expect(waiting.getByText("已汇报", { exact: true })).toBeVisible();
  } finally {
    await other.close();
  }
});

test("dragging to a review gate explicitly freezes the selected delivery even after a reviewer question", async ({ page, browser }) => {
  const ws = await workspace(page);
  const other = await browser.newContext({ baseURL: webUrl });
  try {
    const checker = await other.newPage();
    const reviewer = await joinAsMember(checker, ws);
    const projectId = await reviewProject(page, ws.id, reviewer.id);
    const created = await write(page, "POST", "/api/issues", ws.id, { title: "Report totals", project_id: projectId });
    const task = await created.json() as { id: string; identifier: string };
    const source = await write(page, "POST", `/api/issues/${task.id}/comments`, ws.id, { body: "Published totals, revision one" });
    expect(source.ok()).toBeTruthy();
    const { comment } = await source.json() as { comment: { id: string } };
    expect((await write(checker, "POST", `/api/issues/${task.id}/comments`, ws.id, { body: "What about EU?" })).ok()).toBeTruthy();
    await page.goto(`/${ws.slug}/projects/${projectId}`);
    await startDrag(page, task.identifier, column(page, t("statusInReview")).getByText(t("issueColumnEmpty")), 0.5);
    await page.mouse.up();
    const dialog = page.getByRole("dialog", { name: t("reviewSubmit") });
    const submit = dialog.getByRole("button", { name: t("reviewSubmit"), exact: true });
    await expect(submit).toBeDisabled();
    // The drag library swallows clicks for 50 ms after a drop. Only a script is fast enough to click inside that window.
    await page.waitForTimeout(100);
    await dialog.getByLabel(t("reviewComment")).selectOption({ label: "Published totals, revision one" });
    await expect(dialog.getByRole("paragraph").filter({ hasText: "Published totals, revision one" })).toBeVisible();
    await submit.click();
    await expect(column(page, t("statusInReview")).getByRole("link", { name: "Report totals" })).toBeVisible();
    await checker.goto(`/${ws.slug}/issues/${task.identifier}`);
    const panel = checker.getByRole("region", { name: t("reviewTitle") });
    await panel.getByRole("button", { name: t("reviewTitle"), exact: true }).click();
    await expect(panel.getByText("Published totals, revision one", { exact: true })).toBeVisible();
    await expect(panel.getByText("What about EU?", { exact: true })).toHaveCount(0);
    await expect(panel.getByRole("link", { name: /查看原评论/u })).toHaveAttribute("href", "#comment-" + comment.id);
    await expect(panel.getByRole("button", { name: t("reviewReassign") })).toHaveCount(0);
  } finally {
    await other.close();
  }
});

test("an empty receipt read before a delayed publication remains unresolved and retry returns the one real issue", async ({ page }) => {
  const ws = await workspace(page);
  const draft = await privateDraft(page, ws.id, "Deferred publication");
  await page.goto(`/${ws.slug}/chats/${draft.chatId}`);
  await page.getByRole("button", { name: t("chatIssueCreate") }).click();
  const dialog = page.getByRole("dialog", { name: t("issueNew") });
  let delayed: Request | undefined;
  let originalId: string | undefined;
  await page.route("**" + draft.path, async (route) => {
    if (route.request().method() !== "POST") return route.continue();
    if (!delayed) {
      delayed = route.request();
      await route.abort("connectionreset");
      return;
    }
    const original = await page.request.fetch(delayed);
    expect(original.ok()).toBeTruthy();
    originalId = (await original.json() as { id: string }).id;
    await route.continue();
  });
  const submit = dialog.getByRole("button", { name: t("issueCreate"), exact: true });
  await submit.click();
  await expect(dialog.getByText(t("chatIssueNotCreated"))).toBeVisible();
  await submit.click();
  await expect(page.getByRole("link", { name: /Deferred publication/u })).toBeVisible();
  const lookup = await page.request.get(draft.path, { headers: { "X-Workspace-ID": ws.id } });
  expect(await lookup.json()).toEqual({ issue_id: originalId });
  const list = await page.request.get("/api/issues?q=Deferred%20publication", { headers: { "X-Workspace-ID": ws.id } });
  expect((await list.json() as { issues: { id: string }[] }).issues.map((issue) => issue.id)).toEqual([originalId]);
});

test("project transfers check completed placements and offer delivery when the destination maps active work into review", async ({ page, browser }) => {
  const ws = await workspace(page);
  const other = await browser.newContext({ baseURL: webUrl });
  try {
    const reviewerPage = await other.newPage();
    const reviewer = await joinAsMember(reviewerPage, ws);
    await reviewProject(page, ws.id, reviewer.id, ["todo"]);
    const finishedResponse = await write(page, "POST", "/api/issues", ws.id, { title: "Previous release", status_key: "done" });
    const finished = await finishedResponse.json() as { identifier: string };
    await page.goto(`/${ws.slug}/issues/${finished.identifier}`);
    const projectSelect = page.getByRole("button", { name: t("projects"), exact: true });
    await chooseIssueProperty(page, "projects", "Release");
    await expect(page.getByText(t("reviewFinishedTransfer"))).toBeVisible();
    await expect(projectSelect).toHaveText(t("issueNoProject"));

    const created = await write(page, "POST", "/api/issues", ws.id, { title: "Transfer the release report", status_key: "in_progress" });
    const task = await created.json() as { id: string; identifier: string };
    await page.goto(`/${ws.slug}/issues/${task.identifier}`);
    await chooseIssueProperty(page, "projects", "Release");
    const dialog = page.getByRole("dialog", { name: t("reviewSubmit") });
    const submit = dialog.getByRole("button", { name: t("reviewSubmit"), exact: true });
    await expect(dialog.getByText(/移入项目「Release」/u)).toBeVisible();
    await expect(submit).toBeDisabled();
    await dialog.getByRole("button", { name: t("cancel"), exact: true }).click();
    await expect(projectSelect).toHaveCount(0);
    const original = await page.request.get(`/api/issues/${task.id}`, { headers: { "X-Workspace-ID": ws.id } });
    expect(await original.json()).toMatchObject({ project_id: null, status_key: "in_progress" });
    const historyUrl = `/api/issues/${task.id}/reviews`;
    const history = await page.request.get(historyUrl, { headers: { "X-Workspace-ID": ws.id } });
    expect(await history.json()).toMatchObject({ reviews: [] });

    await chooseIssueProperty(page, "projects", "Release");
    await dialog.getByLabel(t("reviewDelivery")).fill("Release totals reconciled for handoff.");
    await submit.click();
    await expect(dialog).toBeHidden();
    await expect(projectSelect).toHaveText("Release");
    await expect(page.getByRole("button", { name: t("issueStatus"), exact: true })).toHaveText(t("statusInReview"));
    await reviewerPage.goto(`/${ws.slug}/reviews`);
    await expect(reviewerPage.getByText(task.identifier, { exact: true })).toBeVisible();
    await reviewerPage.getByRole("link", { name: "Transfer the release report" }).click();
    await reviewerPage.getByRole("button", { name: t("reviewTitle"), exact: true }).click();
    await expect(reviewerPage.getByRole("region", { name: t("reviewTitle") })
      .getByText("Release totals reconciled for handoff.", { exact: true })).toBeVisible();
    const result = await reviewerPage.request.get(historyUrl, { headers: { "X-Workspace-ID": ws.id } });
    expect((await result.json()).reviews).toEqual([expect.objectContaining({ state: "pending", reviewer_id: reviewer.id, status_key: "in_review" })]);
  } finally {
    await other.close();
  }
});

test("a deleted chat task can be deliberately recreated and a stale browser tab cannot restore its draft", async ({ page, context }) => {
  const ws = await workspace(page);
  const draft = await privateDraft(page, ws.id, "First private excerpt");
  const second = await write(page, "POST", `/api/chats/${draft.chatId}/messages`, ws.id, { body: "Second private excerpt" });
  expect(second.ok()).toBeTruthy();
  const url = `/${ws.slug}/chats/${draft.chatId}`;
  await page.goto(url);
  const first = page.getByRole("article").filter({ hasText: "First private excerpt" });
  await first.getByRole("button", { name: t("chatIssueCreate") }).click();
  const dialog = page.getByRole("dialog", { name: t("issueNew") });
  await dialog.getByLabel(t("issueTitle"), { exact: true }).fill("Published sample");
  const stale = await context.newPage();
  try {
    await stale.goto(url);
    await stale.getByRole("article").filter({ hasText: "Second private excerpt" })
      .getByRole("button", { name: t("chatIssueCreate") }).click();
    const published = page.waitForResponse((r) => new URL(r.url()).pathname === draft.path && r.request().method() === "POST");
    await dialog.getByRole("button", { name: t("issueCreate"), exact: true }).click();
    const original = await (await published).json() as { id: string; identifier: string };
    await expect(first.getByRole("link", { name: /Published sample/u })).toBeVisible();
    const otherDialog = stale.getByRole("dialog", { name: t("issueNew") });
    await otherDialog.getByLabel(t("issueTitle"), { exact: true }).fill("Another draft");
    await otherDialog.getByRole("button", { name: t("cancel"), exact: true }).click();
    expect((await write(stale, "DELETE", `/api/issues/${original.id}`, ws.id)).status()).toBe(204);
    expect((await write(stale, "POST", draft.path, ws.id, { title: "Old automatic retry" })).status()).toBe(410);
    await expect(first.getByText(t("chatIssueDeleted"))).toBeVisible();
    await page.reload();
    await expect(first.getByText(t("chatIssueDeleted"))).toBeVisible();
    await first.getByRole("button", { name: t("chatIssueRecreate") }).click();
    await expect(dialog.getByLabel(t("issueTitle"), { exact: true })).toHaveValue("First private excerpt");
    await dialog.getByLabel(t("issueTitle"), { exact: true }).fill("Replacement sample");
    await dialog.getByRole("button", { name: t("issueCreate"), exact: true }).click();
    const replacement = first.getByRole("link", { name: /Replacement sample/u });
    await expect(replacement).toBeVisible();
    expect(await replacement.innerText()).not.toContain(original.identifier);
    await page.reload();
    await expect(replacement).toBeVisible();
  } finally {
    await stale.close();
  }
});
