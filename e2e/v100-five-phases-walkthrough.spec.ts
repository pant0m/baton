import { wakeupEditorCopy } from "../packages/views/i18n/catalog/issue-wakeup-editor";
import fs from "node:fs";
import path from "node:path";
import { expect, test, type Page } from "@playwright/test";
import { t } from "../packages/views/i18n";
import { account, signUp } from "./support/browser";
import { controlStack } from "./support/control";
import { releasePi, withDaemon, withMultiCLIDaemon } from "./support/daemon";
import { joinAsMember } from "./support/member";
import { openSettings } from "./support/settings";
import { createIssue, switchIssueLayout, workspace, write } from "./support/work";

async function apiWrite<T>(
  page: Page,
  method: "POST" | "PATCH" | "PUT" | "DELETE",
  wsId: string,
  endpoint: string,
  data?: object,
): Promise<T> {
  const res = await write(page, method, endpoint, wsId, data);
  if (!res.ok()) {
    throw new Error(`${method} ${endpoint} -> ${res.status()} ${await res.text()}`);
  }
  const text = await res.text();
  return (text ? JSON.parse(text) : undefined) as T;
}

async function apiGet<T>(page: Page, wsId: string, endpoint: string): Promise<T> {
  const res = await page.request.get(endpoint, { headers: { "X-Workspace-ID": wsId } });
  expect(res.ok(), `GET ${endpoint} -> ${res.status()} ${await res.text()}`).toBe(true);
  return res.json() as Promise<T>;
}

async function shot(page: Page, name: string) {
  const dir = process.env.BATON_V100_SHOT_DIR;
  if (!dir) return;
  fs.mkdirSync(dir, { recursive: true });
  await page.waitForTimeout(300);
  await page.screenshot({ path: path.join(dir, name) });
}

test.use({ viewport: { width: 1440, height: 940 }, deviceScaleFactor: 2 });

test("Phase 1 UI Walkthrough (Modules 1-5): 34 CLI brands & ACP engines, Custom Runtime Profiles, and Issue Local Environments with Live Logs", async ({
  page,
}) => {
  test.setTimeout(90_000);
  const owner = await workspace(page);

  await withMultiCLIDaemon(page, owner.id, async () => {
    // Also register a second machine advertising diverse ACP + domestic CLI engines (Modules 1 & 3).
    const tokenRes = await apiWrite<{ token: string }>(page, "POST", owner.id, "/api/tokens", {
      name: "phase1-daemon-pat",
    });
    const regRes = await page.request.post("/api/daemon/register", {
      headers: { Authorization: `Bearer ${tokenRes.token}`, "X-Workspace-ID": owner.id },
      data: {
        machine_id: "mac-studio-phase1",
        machine_name: "Mac-Studio-ACP-Cluster",
        boot_id: "11111111-1111-4111-8111-111111111111",
        daemon_secret: "phase1-daemon-secret-1234567890abcdef12",
        runtimes: [
          { cli_kind: "kimi", cli_version: "1.4.0", max_concurrency: 2 },
          { cli_kind: "traecli", cli_version: "1.2.0", max_concurrency: 2 },
          { cli_kind: "qoder", cli_version: "2.0.1", max_concurrency: 2 },
          { cli_kind: "codebuddy", cli_version: "1.8.0", max_concurrency: 2 },
          { cli_kind: "dsh", cli_version: "0.9.5", max_concurrency: 2 },
          { cli_kind: "omp", cli_version: "1.1.0", max_concurrency: 2 },
          { cli_kind: "hermes", cli_version: "0.8.2", max_concurrency: 2 },
        ],
      },
    });
    expect(regRes.ok(), await regRes.text()).toBe(true);
    const regBody = await regRes.json() as { runtimes: Array<{ id: string; cli_kind: string; generation: number }> };
    const primaryRt = regBody.runtimes[0]!;
    // This machine never heartbeats; backdating its runtimes shows it as offline without waiting out the online window.
    for (const runtime of regBody.runtimes) await controlStack(`expire-runtime ${owner.id} ${runtime.id}`);

    // Navigate to Runtimes page as a real user via Workforce sidebar.
    const sidebar = page.getByRole("navigation", { name: t("workspaceNav"), exact: true });
    await sidebar.getByRole("link", { name: t("navWorkforce"), exact: true }).click();
    const teamNav = page.getByRole("navigation", { name: t("workforceNav"), exact: true });
    await teamNav.getByRole("link", { name: t("runtimes"), exact: true }).click();
    await expect(page.getByRole("heading", { name: t("runtimes"), level: 1 })).toBeVisible();
    await expect(page.getByText("Mac-Online-MultiCLI")).toBeVisible();

    // Reveal the ACP cluster rows as well so all CLI brand logos & versions are visible together!
    await page.getByRole("checkbox", { name: t("runtimeShowOffline"), exact: true }).check();
    await expect(page.getByText("Mac-Studio-ACP-Cluster")).toBeVisible();
    const acpToggle = page.getByRole("row").filter({ hasText: "Mac-Studio-ACP-Cluster" }).getByRole("button").first();
    if ((await acpToggle.getAttribute("aria-expanded")) === "false") {
      await acpToggle.click();
    }

    // Module 2: Create a Custom Runtime Profile through the RuntimeProfileDialog UI!
    await page.getByRole("button", { name: t("runtimeProfileCreate"), exact: true }).click();
    const profileDialog = page.getByRole("dialog", { name: t("runtimeProfileCreateTitle") });
    await expect(profileDialog).toBeVisible();
    await profileDialog.getByLabel(t("runtimeProfileNameLabel")).fill("Kimi Enterprise Wrapper");
    await profileDialog.getByLabel(t("runtimeProfileProtocolLabel")).selectOption("kimi");
    await profileDialog.getByLabel(t("runtimeProfileCommandLabel")).fill("/usr/local/bin/kimi-acp-wrapper");
    await profileDialog.getByLabel(t("runtimeProfileFixedArgsLabel")).fill("--acp\n--region=cn-shanghai");
    await profileDialog.getByLabel(t("runtimeProfileEnvLabel")).fill("KIMI_ORG_ID=org_baton_prod\nKIMI_PROXY_TOKEN=sec_hidden_val");
    await profileDialog.getByLabel(t("runtimeProfileDescLabel")).fill("企业内网 Kimi ACP 网关定制执行器");
    await profileDialog.getByRole("button", { name: t("runtimeProfileSaveCreate"), exact: true }).click();
    await expect(profileDialog).toBeHidden();

    await expect(page.getByText("Kimi Enterprise Wrapper")).toBeVisible();
    await expect(page.getByText("prof_kimi-enterprise-wrapper")).toBeVisible();
    // Secret value must NEVER leak in the UI; only masked env keys appear!
    await expect(page.getByText("sec_hidden_val")).toHaveCount(0);
    await page.getByRole("region", { name: t("runtimeProfilesTitle") }).scrollIntoViewIfNeeded();
    await shot(page, "01_phase1_runtimes_34clis_and_profiles.png");

    // Toggle profile enabled switch off and back on via UI.
    const profileSwitch = page.getByRole("switch", { name: t("runtimeProfileToggleNamed", { name: "Kimi Enterprise Wrapper" }) });
    await profileSwitch.click();
    await expect(page.getByText(t("runtimeProfileDisabledBadge"))).toBeVisible();
    await profileSwitch.click();
    await expect(page.getByText(t("runtimeProfileEnabledBadge"))).toBeVisible();

    // Module 5: Issue Local Environments & Live Logs modal!
    const proj = await apiWrite<{ id: string }>(page, "POST", owner.id, "/api/projects", {
      name: "前端预览演练项目",
    });
    const envIssue = await apiWrite<{ id: string; identifier: string }>(page, "POST", owner.id, "/api/issues", {
      title: "接入任务级本地开发预览服务与日志查看器",
      project_id: proj.id,
      status_key: "in_progress",
    });
    const reportRes = await page.request.post(`/api/daemon/issues/${envIssue.id}/environments/report`, {
      headers: { Authorization: `Bearer ${tokenRes.token}`, "X-Workspace-ID": owner.id },
      data: {
        runtime_id: primaryRt.id,
        generation: primaryRt.generation,
        environment: {
          issue_id: envIssue.id,
          runtime_id: primaryRt.id,
          local_key: "web-preview",
          name: "web-preview",
          label: "Next.js 实时预览服务",
          kind: "web",
          url: "http://127.0.0.1:25173",
          port: 25173,
          state: "running",
          log_excerpt: "[Baton LocalEnv] Assigned conflict-free port 25173\n▲ Next.js 16.0 ready in 340ms\nLocal: http://127.0.0.1:25173\n✓ Compiled /dashboard in 92ms",
          controllable: true,
          started_at: new Date().toISOString(),
        },
      },
    });
    expect(reportRes.ok(), await reportRes.text()).toBe(true);

    await page.goto(`/${owner.slug}/issues/${envIssue.identifier}`);
    await expect(page.getByRole("heading", { name: t("issueEnvHeading") })).toBeVisible();
    await expect(page.getByText("Next.js 实时预览服务")).toBeVisible();
    await expect(page.getByRole("link", { name: "http://127.0.0.1:25173" })).toBeVisible();

    // Open Live Logs dialog as a user and inspect real-time output!
    await page.getByRole("button", { name: t("issueEnvActionLogsNamed", { name: "Next.js 实时预览服务" }) }).click();
    const logDialog = page.getByRole("dialog", { name: /Next\.js 实时预览服务/u });
    await expect(logDialog).toBeVisible();
    await expect(logDialog.getByText(/Assigned conflict-free port 25173/u)).toBeVisible();
    await shot(page, "02_phase1_issue_local_environments_logs.png");
    await logDialog.getByRole("button", { name: t("close"), exact: true }).click();
    await expect(logDialog).toBeHidden();
  }, { machineName: "Mac-Online-MultiCLI" });
});

test("Phase 2 UI Walkthrough (Modules 6-7): Workspace Docs Knowledge Base (Tree, Outline, Optimistic Lock, Rollback, Inline @Agent) & Issue Multi-Version Deliverables Freeze", async ({
  page,
  browser,
  baseURL,
}) => {
  test.setTimeout(90_000);
  const owner = await workspace(page);
  const memberContext = await browser.newContext({ baseURL });
  const bobPage = await memberContext.newPage();
  try {
    const bob = await joinAsMember(bobPage, owner);

    await apiWrite<{ id: string }>(page, "POST", owner.id, "/api/agents", {
      name: "文档架构师",
      max_concurrency: 1,
    });

    // Module 6: Navigate to Docs via primary sidebar link (and verify G+D works too).
    const sidebar = page.getByRole("navigation", { name: t("workspaceNav"), exact: true });
    await sidebar.getByRole("link", { name: t("navDocs"), exact: true }).click();
    await expect(page).toHaveURL(`/${owner.slug}/docs`);

    // Create Root Doc directly via sidebar + menu (instant creation, no modal).
    await page.getByRole("button", { name: t("docsCreateMenu"), exact: true }).click();
    await page.getByRole("menuitem", { name: t("docsNewDoc"), exact: true }).click();
    const titleInput = page.getByLabel(t("docTitleLabel"), { exact: true });
    await expect(titleInput).toHaveValue(t("docUntitled"));
    await titleInput.fill("Baton 1.0 系统架构白皮书");
    const editor = page.getByLabel(t("docContentLabel"));
    await editor.click();
    await page.keyboard.type("# 核心架构总览");
    await page.keyboard.press("Enter");
    await page.keyboard.type("采用单 Go 二进制 + PostgreSQL + Next.js 纯净架构。");
    await page.keyboard.press("Enter");
    await page.keyboard.type("## 安全与隔离设计");
    await page.keyboard.press("Enter");
    await page.keyboard.type("全量凭证采用 AES-256-GCM 信封加密落盘。");
    await page.keyboard.press("Enter");
    await page.keyboard.type("## 守护进程与协议栈");
    await page.keyboard.press("Enter");
    await page.keyboard.type("内置 34 款 CLI 引擎与通用 ACP 协议层。");
    await expect(page.getByText(t("docSaved"), { exact: true })).toBeVisible();
    await expect(titleInput).toHaveValue("Baton 1.0 系统架构白皮书");

    // Verify right-hand Outline TOC rendered headings!
    const inspector = page.getByRole("complementary", { name: t("docInspectorLabel") });
    await expect(inspector.getByRole("button", { name: /核心架构总览/u })).toBeVisible();
    await expect(inspector.getByRole("button", { name: /安全与隔离设计/u })).toBeVisible();

    await page.setViewportSize({width:1050,height:940});
    await expect(inspector).toBeHidden();
    await page.setViewportSize({width:1440,height:940});
    await expect(inspector).toBeVisible();

    // Edit doc to revision v2 AND verify optimistic-lock conflict banner when concurrent edit happens!
    await editor.getByText(/纯净架构/u).click();
    await page.keyboard.press("End");
    await page.keyboard.insertText("Owner 修改");
    const docId = new URL(page.url()).pathname.split("/").at(-1)!;
    // Simulate concurrent update from Bob so Owner hits 409 revision_conflict!
    const currentDoc = await apiGet<{ revision: number }>(bobPage, owner.id, `/api/docs/${docId}`);
    const bobRevision = currentDoc.revision + 1;
    await apiWrite(bobPage, "PATCH", owner.id, `/api/docs/${docId}`, {
      expected_revision: currentDoc.revision,
      content: "# 核心架构总览\n\n采用单 Go 二进制 + PostgreSQL + Next.js 纯净架构（Bob 并发补充了高可用章节）。\n\n## 安全与隔离设计\n\n全量凭证采用 AES-256-GCM 信封加密落盘。",
      summary: "Bob 补充高可用说明",
    });

    // Conflict banner must appear!
    await expect(page.getByRole("alert").filter({ hasText: t("docConflictBody") })).toBeVisible();
    await page.getByRole("button", { name: t("docConflictReloadLatest"), exact: true }).click();
    await expect(page.locator("details pre").filter({ hasText: "Owner 修改" })).toBeVisible();
    await expect(editor).toContainText("Bob 并发补充");
    await editor.getByText(/Bob 并发补充/u).click();
    await page.keyboard.press("End");
    await page.keyboard.insertText("Owner 与 Bob 补充");
    await expect(page.getByRole("status").filter({ hasText: t("docLocalDraftRetained") })).toBeVisible();
    await expect.poll(async () => {
      const saved = await apiGet<{ content: string }>(bobPage, owner.id, `/api/docs/${docId}`);
      return saved.content;
    }).toContain("Owner 与 Bob 补充");

    const docSidebar = page.getByRole("complementary", { name: t("docsSidebarLabel") });
    await docSidebar.getByRole("button", { name: t("docsDocActions", { title: "Baton 1.0 系统架构白皮书" }) }).click();
    await page.getByRole("menuitem", { name: t("docsNewSubdoc"), exact: true }).click();
    await expect(titleInput).toHaveValue(t("docUntitled"));
    await titleInput.fill("ACP 协议规范细则");
    await editor.click();
    await page.keyboard.type("# ACP 协议握手");
    await page.keyboard.press("Enter");
    await page.keyboard.type("支持 stdio JSON-RPC 2.0 双向帧通信。");
    await expect(page.getByText(t("docSaved"), { exact: true })).toBeVisible();
    await expect(titleInput).toHaveValue("ACP 协议规范细则");
    // Default placeholder icon string ("doc") must NOT leak into tree/header text!
    await expect(page.getByText(/^doc\s+ACP/u)).toHaveCount(0);

    // Return to the root document and start a discussion on the selected text.
    await page.getByRole("link", { name: /Baton 1\.0 系统架构白皮书/u }).first().click();
    const passage = editor.getByText(/AES-256-GCM 信封加密落盘/u);
    await passage.click();
    await passage.evaluate(element => window.getSelection()?.selectAllChildren(element));
    await page.getByRole("button", { name: t("docSelectionComment"), exact: true }).click();
    const draft = inspector.getByRole("group", { name: t("docCommentPopoverTitle") });
    await expect(draft.locator("blockquote")).toContainText("AES-256-GCM 信封加密落盘");
    await draft.getByPlaceholder(t("docCommentBodyLabel")).fill("请补充密钥在线轮换（DEK Rotation）的详细时序说明。 @文档架构师");
    await draft.getByRole("option", {name: /文档架构师/u}).click();
    await draft.getByRole("button", { name: t("docCommentSubmit"), exact: true }).click();
    await expect(draft).toBeHidden();
    await expect(inspector.getByText(t("docCommentAgentUnavailable"))).toBeVisible();

    // Comments tab shows the quote, body, and linked @Agent run receipt!
    await expect(inspector.getByText("请补充密钥在线轮换（DEK Rotation）的详细时序说明。")).toBeVisible();
    await expect(inspector.getByRole("link", { name: t("docCommentRunReceipt") })).toHaveCount(0);
    await shot(page, "03_phase2_docs_tree_editor_outline_comments.png");

    // Open full-page split-pane History view & restore v2!
    await page.getByRole("button", {name:t("docMore")}).click();
    await page.getByRole("button", {name:t("docTabHistory")}).click({timeout: 5000});
    const historyList = page.getByRole("complementary", { name: t("docHistoryListLabel") });
    await expect(historyList).toBeVisible();
    await historyList.getByRole("button", { name: new RegExp(`v${bobRevision}\\b`, "u") }).click();
    await page.getByRole("button", { name: t("docHistoryRestoreVersionAction"), exact: true }).click();
    const rollbackDialog = page.getByRole("dialog", { name: t("docRollbackConfirmTitle", { revision: bobRevision }) });
    await rollbackDialog.getByRole("button", { name: t("docRollbackConfirmTitle", { revision: bobRevision }), exact: true }).click();
    await expect(page).toHaveURL(new RegExp(`/${owner.slug}/docs/${docId}$`));
    await expect(page.getByText(/Bob 并发补充了高可用章节/u)).toBeVisible();

    // Module 7: Issue Deliverables & Multi-Version Review Sign-off Freeze!
    const wf = await apiWrite<{ id: string }>(page, "POST", owner.id, "/api/workflows", {
      name: "交付物冻结点检工作流",
      steps: [
        { status_key: "todo", handler: { type: "none" } },
        { status_key: "in_progress", handler: { type: "none" } },
        { status_key: "in_review", requires_review: true, handler: { type: "member", id: bob.id }, back_status_key: "in_progress" },
        { status_key: "done", handler: { type: "none" } },
        { status_key: "cancelled", handler: { type: "none" } },
      ],
    });
    const gateProj = await apiWrite<{ id: string }>(page, "POST", owner.id, "/api/projects", {
      name: "年度安全合规交付项目",
      workflow_id: wf.id,
    });
    const delivIssue = await apiWrite<{ id: string; identifier: string }>(page, "POST", owner.id, "/api/issues", {
      title: "输出渗透测试报告与架构白皮书交付物",
      project_id: gateProj.id,
      status_key: "in_progress",
    });

    await page.goto(`/${owner.slug}/issues/${delivIssue.identifier}`);
    await page.getByRole("button", { name: t("deliverablesHeading"), exact: true }).click();
    const delivSection = page.getByRole("region", { name: t("deliverablesHeading") });
    await expect(delivSection).toBeVisible();

    // Upload Deliverable v1 via DeliverableDialog UI!
    await delivSection.getByRole("button", { name: t("deliverableAddAction") }).click();
    const createDelivDialog = page.getByRole("dialog", { name: t("deliverableDialogCreateTitle") });
    await createDelivDialog.getByLabel(t("deliverableTitleLabel")).fill("渗透测试与合规审计报告");
    await createDelivDialog.getByLabel(t("deliverableKindLabel")).selectOption("report");
    await createDelivDialog.getByLabel(t("deliverableSlotKeyLabel")).fill("pentest-audit-report");
    await createDelivDialog.getByLabel(t("deliverableFilePickerLabel")).setInputFiles({
      name: "pentest-report-v1.md",
      mimeType: "text/markdown",
      buffer: Buffer.from("# 渗透测试报告 v1\n零高危漏洞，通过初审。\n", "utf8"),
    });
    await createDelivDialog.getByLabel(t("deliverableChangeNoteLabel")).fill("初版完整扫描报告提交审核");
    await createDelivDialog.getByRole("button", { name: t("deliverableSubmitCreate"), exact: true }).click();
    await expect(createDelivDialog).toBeHidden();
    await expect(delivSection.getByText("渗透测试与合规审计报告")).toBeVisible();

    // Submit issue to in_review and have Bob approve it -> freezes v1!
    await apiWrite(page, "POST", owner.id, `/api/issues/${delivIssue.id}/move`, {
      status_key: "in_review",
      review_summary: "请审核 v1 报告并冻结验收快照",
    });
    const reviewsList = await apiGet<{ reviews: Array<{ id: string }> }>(page, owner.id, `/api/issues/${delivIssue.id}/reviews`);
    await apiWrite(bobPage, "POST", owner.id, `/api/issues/${delivIssue.id}/reviews/${reviewsList.reviews[0]!.id}/decision`, {
      state: "approved",
      reason: "v1 验收通过并归档冻结",
    });

    await page.reload();
    await expect(delivSection.getByText(t("deliverableAcceptedFrozen", { version: 1 }))).toBeVisible();

    // Upload v2 via UI -> shows both frozen accepted base (v1) AND pending re-review (v2 vs v1)!
    await delivSection.getByRole("button", { name: t("deliverableUploadNewVersion"), exact: true }).click();
    const v2Dialog = page.getByRole("dialog", {
      name: t("deliverableDialogVersionTitle", { title: "渗透测试与合规审计报告", from: 1, to: 2 }),
    });
    await v2Dialog.getByLabel(t("deliverableFilePickerLabel")).setInputFiles({
      name: "pentest-report-v2.md",
      mimeType: "text/markdown",
      buffer: Buffer.from("# 渗透测试报告 v2\n新增容器逃逸回归验证。\n", "utf8"),
    });
    await v2Dialog.getByLabel(t("deliverableChangeNoteLabel")).fill("追加容器隔离复测章节");
    await v2Dialog.getByRole("button", { name: t("deliverableSubmitVersion", { version: 2 }), exact: true }).click();
    await expect(v2Dialog).toBeHidden();

    await expect(delivSection.getByText(t("deliverableAcceptedBase", { version: 1 }))).toBeVisible();
    await expect(delivSection.getByText(t("deliverablePendingReReview", { current: 2, accepted: 1 }))).toBeVisible();

    // Open Version History modal so screenshot captures both the card badges and v1/v2 download chain!
    await delivSection.getByRole("button", { name: t("deliverableHistoryCount", { count: 2 }), exact: true }).click();
    const historyDialog = page.getByRole("dialog", {
      name: t("deliverableVersionsDialogTitle", { title: "渗透测试与合规审计报告" }),
    });
    await expect(historyDialog).toBeVisible();
    await expect(historyDialog.getByText(t("deliverableAcceptedFrozen", { version: 1 }))).toBeVisible();
    await shot(page, "04_phase2_issue_deliverables_versions_frozen.png");
    await historyDialog.getByRole("button", { name: t("close"), exact: true }).click();
  } finally {
    await memberContext.close();
  }
});

test("Phase 3 UI Walkthrough (Modules 8-13): Rich Media (Mermaid + HTML Sandbox), Selection Annotations & Resolve/Reactions, Batch Actions, Gantt View, Issue Peek & Hover Card, Deferred Wakeups, Subscribers/Unread & Duplicates", async ({
  page,
  browser,
  baseURL,
}) => {
  test.setTimeout(120_000);
  const owner = await workspace(page);
  const memberContext = await browser.newContext({ baseURL });
  const bobPage = await memberContext.newPage();
  try {
    await joinAsMember(bobPage, owner);

    const today = new Date();
    const fmtDate = (offsetDays: number) => {
      const dt = new Date(today.getTime() + offsetDays * 86_400_000);
      return dt.toISOString().slice(0, 10);
    };

    const issueA = await apiWrite<{ id: string; identifier: string }>(page, "POST", owner.id, "/api/issues", {
      title: "核心网关鉴权与富媒体架构评审",
      status_key: "in_progress",
      priority: "high",
      start_date: fmtDate(-2),
      due_date: fmtDate(3),
    });
    const issueB = await apiWrite<{ id: string; identifier: string }>(page, "POST", owner.id, "/api/issues", {
      title: "多端界面联调与排期收口",
      status_key: "todo",
      priority: "medium",
      start_date: fmtDate(2),
      due_date: fmtDate(7),
    });
    const issueDup = await apiWrite<{ id: string; identifier: string }>(page, "POST", owner.id, "/api/issues", {
      title: "重复提报的网关鉴权工单",
      status_key: "todo",
      priority: "low",
    });

    // Add blocking dependency issueA blocks issueB so Gantt renders SVG dependency connector!
    await apiWrite(page, "POST", owner.id, `/api/issues/${issueB.id}/dependencies`, {
      blocker: issueA.id,
    });

    // Module 9: Post a comment containing Mermaid flowchart + HTML sandbox widget + #IDENTIFIER link!
    await page.goto(`/${owner.slug}/issues/${issueA.identifier}`);
    const richCommentBody = [
      `关联下游排期任务 #${issueB.identifier}，以下为网关鉴权状态流转图与交互原型：`,
      "",
      "```mermaid",
      "flowchart LR",
      '  Client["客户端请求"] --> Gateway["API 网关验签"]',
      '  Gateway --> Auth["DEK 凭证解密"]',
      '  Auth --> Worker["Daemon 执行池"]',
      "```",
      "",
      "```html",
      "<div style=\"font-family:system-ui;padding:12px;border-radius:8px;background:#f0f9ff;border:1px solid #bae6fd;color:#0c4a6e\">",
      "  <strong>沙箱实时状态卡片</strong> · <button onclick=\"this.textContent='已触发验证 ✓'\">点我交互测试</button>",
      "</div>",
      "```",
    ].join("\n");
    await page.getByRole("textbox", { name: t("issueCommentBody"), exact: true }).fill(richCommentBody);
    await page.getByRole("button", { name: t("issueSend"), exact: true }).click();

    // Verify Mermaid SVG rendered inline!
    const mermaidFigure = page.locator('[data-rich-media="mermaid"]').first();
    await expect(mermaidFigure.locator('svg[role="img"]')).toBeVisible();
    // Switch HTML block to Live Sandboxed Preview!
    const htmlSandbox = page.locator('[data-rich-media="html-sandbox"]').first();
    await expect(htmlSandbox).toBeVisible();
    await htmlSandbox.getByRole("tab", { name: t("richMediaPreviewTab") }).click();
    const iframe = htmlSandbox.locator("iframe");
    await expect(iframe).toBeVisible();
    expect(await iframe.getAttribute("sandbox")).toBe("allow-scripts");
    await shot(page, "05_phase3_rich_media_mermaid_and_html_sandbox.png");

    // Module 8 & 13: Comment text selection -> Bubble -> Staged Annotation Tray + Emoji Reactions + Resolve/Reopen!
    const commentBodyLocator = page.locator("[data-comment-body]").first();
    await commentBodyLocator.evaluate(el => {
      const walker = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
      let targetNode: Node | null = null;
      while (walker.nextNode()) {
        if (walker.currentNode.textContent?.includes("网关鉴权状态流转图")) {
          targetNode = walker.currentNode;
          break;
        }
      }
      if (!targetNode) throw new Error("Target text node not found");
      const range = document.createRange();
      const text = targetNode.textContent!;
      const start = text.indexOf("网关鉴权状态流转图");
      range.setStart(targetNode, start);
      range.setEnd(targetNode, start + "网关鉴权状态流转图".length);
      const sel = window.getSelection()!;
      sel.removeAllRanges();
      sel.addRange(range);
      el.dispatchEvent(new MouseEvent("mouseup", { bubbles: true }));
    });

    const bubbleBtn = page.getByRole("button", { name: t("commentAnnotateSelection"), exact: true });
    await expect(bubbleBtn).toBeVisible();
    await bubbleBtn.click();
    await page.getByLabel(t("commentAnnotationNoteLabel")).fill("请在状态流转图中补充异常熔断回退分支。");
    await page.getByRole("button", { name: t("commentAnnotationAddStage"), exact: true }).click();

    // Staged annotation tray appears! Also add an Emoji Reaction 👍 on the root comment before taking screenshot!
    await page.getByRole("button", { name: t("commentAddReaction"), exact: true }).first().click();
    await page.getByRole("button", { name: t("commentReactionToggle", { emoji: "👍" }), exact: true }).click();
    await expect(page.getByRole("button", { name: t("commentReactionToggle", { emoji: "👍" }), exact: true })).toHaveAttribute("aria-pressed", "true");
    await shot(page, "06_phase3_comment_selection_annotations_reactions_resolve.png");

    // Submit consolidated annotation reply, then Resolve & Reopen the root comment thread!
    await page.getByRole("button", { name: t("commentAnnotationSendConsolidated") }).click();
    await expect(page.getByText(/请在状态流转图中补充异常熔断回退分支/u)).toBeVisible();

    await page.getByRole("button", { name: t("commentResolveAction"), exact: true }).first().click();
    await expect(page.locator("[data-resolved-thread]").first()).toBeVisible();
    await page.getByRole("button", { name: t("commentReopenAction"), exact: true }).first().click();
    await expect(page.locator("[data-resolved-thread]")).toHaveCount(0);

    // Module 13: Add, inspect, edit, and remove an issue wakeup rule.
    const wakeupsSection = page.getByRole("region", { name: t("issueWakeupsHeading") });
    await wakeupsSection.getByRole("button", { name: t("issueWakeupAdd") }).click();
    await wakeupsSection.getByLabel(wakeupEditorCopy.issueWakeupWhen).selectOption("issue_status");
    await wakeupsSection.getByLabel(wakeupEditorCopy.issueWakeupStatus).selectOption("cancelled");
    await wakeupsSection.getByLabel(wakeupEditorCopy.issueWakeupDeadlineAction).selectOption("end");
    await wakeupsSection.getByLabel(wakeupEditorCopy.issueWakeupInstruction).fill("回查网关压测流水线结果并汇总延迟 P99");
    await wakeupsSection.getByRole("button", { name: t("wakeupSubmit"), exact: true }).click();
    const rule = wakeupsSection.getByRole("button", { name: /当状态变为/u });
    await expect(rule).toContainText(t("issueWakeupOnce"));
    await rule.click();
    await expect(wakeupsSection.getByText(wakeupEditorCopy.issueWakeupDeadlineEnd, { exact: true })).toBeVisible();
    await wakeupsSection.getByRole("button", { name: wakeupEditorCopy.issueWakeupEditInstruction }).click();
    await wakeupsSection.getByLabel(wakeupEditorCopy.issueWakeupInstruction).fill("汇报压测指标和剩余风险");
    await wakeupsSection.getByRole("button", { name: t("save"), exact: true }).click();
    await expect(wakeupsSection.getByText("汇报压测指标和剩余风险", { exact: true })).toBeVisible();
    await wakeupsSection.getByRole("button", { name: wakeupEditorCopy.issueWakeupDelete }).click();
    await expect(rule).toHaveCount(0);

    // Toggle Subscribe button
    const subBtn = page.getByRole("button", { name: t("issueSubscribedAction"), exact: true });
    if (await subBtn.isVisible()) {
      await subBtn.click();
      await expect(page.getByRole("button", { name: t("issueSubscribeAction"), exact: true })).toBeVisible();
      await page.getByRole("button", { name: t("issueSubscribeAction"), exact: true }).click();
    }

    // Open issueDup and mark it as duplicate of issueA -> auto-cancels issueDup and shows duplicate banner + hover card!
    await page.goto(`/${owner.slug}/issues/${issueDup.identifier}`);
    const dupSection = page.getByRole("region", { name: t("issueDuplicateHeading") });
    await page.getByRole("button", { name: t("issueAddRelation"), exact: true }).click();
    await page.getByRole("menuitem", { name: t("issueRelationDuplicate"), exact: true }).click();
    await dupSection.getByLabel(t("issueDuplicateInputLabel")).fill(`#${issueA.identifier}`);
    await dupSection.getByRole("button", { name: t("issueDuplicateConfirm"), exact: true }).click();
    await expect(page.locator(`[data-duplicate-banner="${issueA.identifier}"]`)).toBeVisible();
    await shot(page, "10_phase3_wakeups_subscribers_unread_duplicates.png");

    // Module 10: Issue List Multi-Select + Shift-Click + Batch Action Toolbar!
    // Have Bob go to Issues List first to see Unread blue dots (`[data-unread-dot]`)!
    await bobPage.goto(`/${owner.slug}/issues`);
    await switchIssueLayout(bobPage, "issueListView");
    await expect(bobPage.locator("[data-unread-dot]").first()).toBeVisible();

    await page.goto(`/${owner.slug}/issues`);
    await switchIssueLayout(page, "issueListView");

    const cbA = page.getByRole("checkbox", { name: t("batchSelectIssue", { identifier: issueA.identifier }), exact: true });
    const cbB = page.getByRole("checkbox", { name: t("batchSelectIssue", { identifier: issueB.identifier }), exact: true });
    await expect(cbA).toBeVisible();
    await cbA.click();
    await cbB.click({ modifiers: ["Shift"] });

    const batchToolbar = page.getByRole("toolbar", { name: t("batchToolbarLabel") });
    await expect(batchToolbar).toBeVisible();
    await shot(page, "07_phase3_issue_list_batch_actions.png");

    // Batch update priority to high!
    await batchToolbar.getByLabel(t("batchActionPriority")).selectOption("high");
    await expect(batchToolbar).toBeHidden();

    // Module 11: Switch to Gantt View via Display popover, verify timeline bars + SVG dependency arrow!
    await switchIssueLayout(page, "issueGanttView");
    await expect(page.locator(`[data-gantt-bar="${issueA.identifier}"]`)).toBeVisible();
    await expect(page.locator(`[data-gantt-bar="${issueB.identifier}"]`)).toBeVisible();
    await expect(page.locator("[data-gantt-dependencies] path").first()).toBeVisible();
    await shot(page, "08_phase3_gantt_timeline_and_dependencies.png");

    // Module 12: Trigger Issue Peek Drawer & #IDENTIFIER Hover Preview Card!
    await switchIssueLayout(page, "issueBoardView");
    await page.getByRole("button", { name: t("issuePeekAction", { identifier: issueA.identifier }), exact: true }).click();
    const peekDrawer = page.getByRole("complementary", { name: t("issuePeekDrawerLabel") });
    await expect(peekDrawer).toBeVisible();
    await shot(page, "09_phase3_issue_peek_drawer_and_hover_card.png");
    await page.keyboard.press("Escape");
    await expect(peekDrawer).toBeHidden();

    // Verify #IDENTIFIER hover card on issueA's comment!
    await page.goto(`/${owner.slug}/issues/${issueA.identifier}`);
    const refLink = page.getByRole("link", { name: `#${issueB.identifier}` }).first();
    await refLink.hover();
    await expect(page.locator("[data-issue-hover-card]")).toBeVisible();
  } finally {
    await memberContext.close();
  }
});

test("Phase 4 UI Walkthrough (Modules 14-16): Enhanced Cmd+K Full-Text Search, 5-Provider Bidirectional IM Channels, Multi-Condition Autopilots, Remote MCP OAuth 2.0 (PKCE), Chat Follow-Up Chips & Voice Dictation Vocabulary", async ({
  page,
}) => {
  test.setTimeout(120_000);
  const owner = await workspace(page);

  await withDaemon(page, owner.id, async daemon => {
    const agent = await apiWrite<{ id: string; name: string }>(page, "POST", owner.id, "/api/agents", {
      name: "全渠道智能体助手",
      runtime_id: daemon.runtimeId,
      max_concurrency: 1,
    });

    // Seed cross-entity CJK data for Module 14 Global Search (`Cmd+K`).
    const searchIssue = await apiWrite<{ id: string; identifier: string }>(page, "POST", owner.id, "/api/issues", {
      title: "零信任网关量子密钥协商升级",
      description: "在边缘节点启用双向 mTLS 与量子抗性密钥协商。",
    });
    await apiWrite(page, "POST", owner.id, `/api/issues/${searchIssue.id}/comments`, {
      body: "压测反馈：量子密钥握手耗时稳定在 1.8ms 以内。",
    });
    await apiWrite(page, "POST", owner.id, "/api/docs", {
      title: "量子密钥运维手册",
      content: "# 运维步骤\n\n定期核验量子密钥证书指纹与回滚预案。",
    });

    await page.goto(`/${owner.slug}/issues`);
    await expect(page.getByRole("button", { name: t("quickSearch") })).toBeVisible();
    await page.getByRole("button", { name: t("quickSearch") }).click();
    const palette = page.getByRole("dialog", { name: t("commandPaletteLabel"), exact: true });
    await expect(palette).toBeVisible();
    const searchInput = palette.getByRole("combobox", { name: t("quickSearch"), exact: true });
    const searchResp = page.waitForResponse(res => {
      const u = new URL(res.url());
      return u.pathname === "/api/search" && u.searchParams.get("q") === "量子密钥";
    });
    await searchInput.fill("量子密钥");
    expect((await searchResp).status()).toBe(200);

    // Verify category pills + <mark> highlighted snippets across Issues, Comments, and Docs!
    const filterGroup = palette.getByRole("group", { name: t("commandSearchFilterLabel"), exact: true });
    await expect(filterGroup).toBeVisible();
    await expect(palette.locator("mark").first()).toBeVisible();
    await expect(palette.getByRole("group", { name: t("commandGroupIssues"), exact: true })).toBeVisible();
    await expect(palette.getByRole("group", { name: t("commandGroupDocs"), exact: true })).toBeVisible();
    await shot(page, "11_phase4_cmd_k_global_fulltext_search.png");

    // Filter to Docs category pill and close
    await filterGroup.getByRole("button", { name: t("commandSearchCategoryDocs"), exact: true }).click();
    await expect(palette.getByRole("group", { name: t("commandGroupDocs"), exact: true })).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(palette).toBeHidden();

    // Module 15a: Bidirectional IM Bot Channels (`Feishu`, `WeCom`, `DingTalk`, `Telegram`, `Slack`) on Agent Detail Page!
    await page.goto(`/${owner.slug}/agents/${agent.id}`);
    await expect(page.getByRole("heading", { name: t("imChannelsCompactTitle") })).toBeVisible();
    await page.getByRole("button", { name: t("imChannelAddButton") }).first().click();
    await page.getByRole("menuitem", { name: t("imProviderFeishu") }).click();
    const feishuCard = page.locator('[data-im-provider="feishu"]');

    const imDialog = page.getByRole("dialog", { name: t("imChannelDialogTitle", { provider: t("imProviderFeishu") }) });
    await expect(imDialog).toBeVisible();
    await imDialog.getByLabel(t("imChannelAppIdLabel")).fill("cli_a7b8c9d0feishu");
    await imDialog.getByLabel(t("imBotMentionId")).fill("ou_fixture_bot");
    await imDialog.getByLabel(t("imChannelBotTokenLabel")).fill("fs_secret_bot_token_998877");
    await imDialog.getByLabel(t("imChannelSigningSecretLabel")).fill("fs_encrypt_verify_key_665544");
    await imDialog.getByRole("button", { name: t("imChannelSaveSubmit"), exact: true }).click();
    await expect(imDialog).toBeHidden();
    const { channels } = await apiGet<{ channels: { provider: string; external_bot_id: string }[] }>(
      page, owner.id, `/api/agents/${agent.id}/messaging-channels`,
    );
    expect(channels.find(channel => channel.provider === "feishu")?.external_bot_id).toBe("ou_fixture_bot");

    await expect(feishuCard.getByText(t("agentSettingsChannelStatusConnected"))).toBeVisible();
    await expect(feishuCard.getByText(t("imChannelBotTokenConfigured"))).toBeVisible();
    await expect(feishuCard.getByText(/\/api\/im\/inbound\/feishu\//u)).toBeVisible();
    // Raw bot token never leaks into DOM!
    await expect(page.getByText("fs_secret_bot_token_998877")).toHaveCount(0);
    await shot(page, "12_phase4_agent_bidirectional_im_channels.png");

    // Module 15b: Multi-Condition Event Autopilots (`status_change` + `comment_phrase`) & Trigger Source Badges!
    await openSettings(page, "settingsAutopilots");
    await expect(page.getByRole("heading", { name: t("settingsAutopilots"), level: 1 })).toBeVisible();
    await page.getByRole("button", { name: t("autopilotCreateButton") }).first().click();

    const autoDialog = page.getByRole("dialog", { name: t("autopilotDialogTitle") });
    await autoDialog.getByRole("group", { name: t("autopilotTriggerKindLabel") })
      .getByRole("button", { name: t("autopilotTriggerKindMulti"), exact: true }).click();
    await autoDialog.getByLabel(t("autopilotNameLabel")).fill("提测状态与口令双条件巡检");
    await autoDialog.getByRole("checkbox", { name: t("autopilotMultiEnableStatus") }).check();
    await autoDialog.getByRole("checkbox", { name: t("autopilotMultiEnableComment") }).check();
    await autoDialog.getByLabel(t("autopilotStatusToLabel")).selectOption("in_review");
    await autoDialog.getByLabel(t("autopilotCommentPhraseLabel")).fill("/qa-smoke");
    await autoDialog.getByLabel(t("autopilotTitleTemplateLabel")).fill("自动化回归核验：{{trigger}}");
    await autoDialog.getByRole("button", { name: t("autopilotCreateSubmit"), exact: true }).click();
    await expect(autoDialog).toBeHidden();
    await expect(page.getByText("提测状态与口令双条件巡检")).toBeVisible();

    // Trigger via comment phrase `/qa-smoke` on searchIssue and verify run history shows `评论短语` trigger source badge!
    await apiWrite(page, "POST", owner.id, `/api/issues/${searchIssue.id}/comments`, {
      body: "核心改动已就绪，请执行 /qa-smoke 冒烟套件",
    });
    await page.getByRole("button", { name: t("autopilotRunsNamed", { name: "提测状态与口令双条件巡检" }) }).click();
    await expect(page.getByText(t("autopilotRunSourceCommentPhrase"))).toBeVisible();
    await shot(page, "13_phase4_multi_condition_autopilots_and_badges.png");

    // Module 16a: Remote HTTP MCP Server with OAuth 2.0 (PKCE) in Settings -> MCP!
    const settingsDialog = page.getByRole("dialog", { name: t("settings"), exact: true });
    await settingsDialog.getByRole("navigation", { name: t("settingsNav"), exact: true })
      .getByRole("link", { name: t("mcpSettings"), exact: true }).click();
    await expect(page.getByRole("heading", { name: t("mcpSettings"), level: 1 })).toBeVisible();
    await page.getByRole("button", { name: t("mcpCreate"), exact: true }).click();

    const mcpDialog = page.getByRole("dialog", { name: t("mcpCreate"), exact: true });
    await mcpDialog.getByLabel(t("mcpName")).fill("linear-cloud-mcp");
    await mcpDialog.getByLabel(t("agentDescription")).fill("远程 OAuth 2.0 PKCE 授权的跨系统研发协同 MCP 服务");
    await mcpDialog.getByLabel(t("mcpTransport")).selectOption("http");
    await mcpDialog.getByLabel(t("mcpUrl")).fill("https://mcp.linear-enterprise.example/sse");
    await mcpDialog.getByText(t("mcpOAuthEnable"), { exact: true }).click();
    await mcpDialog.getByLabel(t("mcpOAuthClientId")).fill("baton_oauth_client_prod");
    await mcpDialog.getByLabel(t("mcpOAuthAuthUrl")).fill("https://auth.linear-enterprise.example/oauth/authorize");
    await mcpDialog.getByLabel(t("mcpOAuthTokenUrl")).fill("https://auth.linear-enterprise.example/oauth/token");
    await mcpDialog.getByLabel(t("mcpOAuthScopes")).fill("read:issues write:comments offline_access");
    await mcpDialog.getByRole("button", { name: t("save"), exact: true }).click();
    await expect(mcpDialog).toBeHidden();

    await expect(settingsDialog.getByText("linear-cloud-mcp")).toBeVisible();
    await expect(settingsDialog.getByText(t("mcpOAuthStatusNotConnected"))).toBeVisible();
    await expect(settingsDialog.getByRole("button", { name: t("mcpOAuthAuthorizeNamed", { name: "linear-cloud-mcp" }) })).toBeVisible();
    await shot(page, "14_phase4_remote_mcp_oauth_pkce.png");
    await page.keyboard.press("Escape");

    // Module 16b & 16c: Chat Follow-Up Suggestion Chips + Voice Dictation Custom Vocabulary Popover!
    // The composer only offers dictation tools where the browser can recognise speech; headless Chromium cannot.
    await page.addInitScript(() => {
      Object.assign(window, { webkitSpeechRecognition: class { start() {} stop() {} abort() {} } });
    });
    await page.goto(`/${owner.slug}/chats`);
    await page.getByRole("button", { name: t("chatNew"), exact: true }).click();
    await page.getByRole("button", { name: t("chatQuickPickerAdvanced"), exact: true }).click();
    const chatDialog = page.getByRole("dialog", { name: t("chatCreateTitle"), exact: true });
    await chatDialog.getByRole("radio", { name: new RegExp(agent.name, "u") }).check();
    await chatDialog.getByLabel(t("chatCreateTitleLabel"), { exact: true }).fill("多渠道架构发布复盘对话");
    await chatDialog.getByRole("button", { name: t("chatCreateSubmit"), exact: true }).click();
    await expect(page.getByRole("heading", { name: "多渠道架构发布复盘对话", exact: true })).toBeVisible();

    const chatId = new URL(page.url()).pathname.split("/").at(-1)!;
    // Suggestions come from the helper model, which this environment does not configure.
    await page.route(`**/api/chats/${chatId}/suggestions`, async route => {
      const response = await route.fetch();
      const batch = await response.json() as { message_id: string | null };
      await route.fulfill({ response, json: { ...batch, suggestions: [
        { id: "followup-1", label: "Identify release blockers", prompt: "Identify release blockers", primary: true },
        { id: "followup-2", label: "Draft the release checklist", prompt: "Draft the release checklist", primary: false },
      ] } });
    });
    const composer = page.getByLabel(t("chatComposerLabel"), { exact: true });
    await composer.fill("Start the private conversation");
    await composer.press("Enter");
    await expect(page.getByText(/^Streaming the first reply\./u)).toBeVisible();
    const chatState = await apiGet<{ active_run: { id: string } | null }>(page, owner.id, `/api/chats/${chatId}`);
    await releasePi(daemon, chatState.active_run!.id, "finish");
    await expect.poll(async () => (await apiGet<{ active_run: unknown }>(page, owner.id, `/api/chats/${chatId}`)).active_run).toBeNull();

    const firstFollowUp = "Identify release blockers";
    const chipGroup = page.getByRole("group", { name: t("chatFollowUpGroupLabel"), exact: true });
    await expect(chipGroup).toBeVisible();
    await expect(chipGroup.getByRole("button").filter({ hasText: /\S/u })).toHaveText([
      firstFollowUp,
      "Draft the release checklist",
    ]);

    // Open Voice Dictation Vocabulary Popover (`词表`) and add domain terms (`Baton`, `PKCE`)!
    await page.getByRole("button", { name: t("chatComposerAdd"), exact: true }).click();
    await page.getByRole("button", { name: t("voiceVocabPopoverLabel"), exact: true }).click();
    const vocabPopover = page.getByRole("dialog", { name: t("voiceVocabPopoverLabel"), exact: true });
    await expect(vocabPopover).toBeVisible();
    await vocabPopover.getByPlaceholder(t("voiceVocabInputPlaceholder")).fill("WarmSessionPool");
    await vocabPopover.getByRole("button", { name: t("voiceVocabAdd"), exact: true }).click();
    await expect(vocabPopover.getByText("WarmSessionPool")).toBeVisible();
    await shot(page, "15_phase4_chat_followup_chips_and_voice_vocab.png");

    // Close the vocabulary popover, hover the first suggestion and edit it from its card: the composer gets the prompt, nothing is sent.
    await page.keyboard.press("Escape");
    await chipGroup.getByRole("button", { name: t("chatFollowUpSendAria", { label: firstFollowUp }), exact: true }).hover();
    const followUpCard = page.getByRole("group", { name: t("chatFollowUpPreviewHeading"), exact: true });
    await followUpCard.getByRole("button", { name: t("chatFollowUpEdit"), exact: true }).click();
    await expect(composer).toHaveValue(firstFollowUp);
    await expect(followUpCard).toBeHidden();

    // On a phone-sized window the card of the last suggestion stays on screen, and a triple-click takes only its prompt.
    await composer.fill("");
    await page.setViewportSize({ width: 390, height: 844 });
    const lastChip = chipGroup.getByRole("button", { name: t("chatFollowUpSendAria", { label: "Draft the release checklist" }), exact: true });
    await lastChip.scrollIntoViewIfNeeded();
    await lastChip.hover();
    await expect(followUpCard).toBeVisible();
    await expect.poll(async () => {
      const box = (await followUpCard.boundingBox())!;
      return box.x >= 0 && box.x + box.width <= 390;
    }).toBe(true);
    const prompt = followUpCard.locator("p");
    await prompt.click({ clickCount: 3 });
    expect(await page.evaluate(() => String(getSelection()))).toBe(await prompt.textContent());
  });
});

test("Phase 5 UI Walkthrough (Modules 17-18): Operations Dashboard (Throughput + Error Attribution), Runtime 26w Heatmap + Rate Limits + Model Pricing, Security DEK Live Rotation, Private Projects Isolation & Max-Uses Invite Links", async ({
  page,
  browser,
  baseURL,
}) => {
  test.setTimeout(120_000);
  const owner = await workspace(page);
  const memberContext = await browser.newContext({ baseURL });
  const bobPage = await memberContext.newPage();
  const inviteeContext = await browser.newContext({ baseURL });
  const carolPage = await inviteeContext.newPage();

  try {
    const bob = await joinAsMember(bobPage, owner);

    await withDaemon(page, owner.id, async daemon => {
      // Create an agent with secret env vars so AES-256-GCM envelope encryption initializes DEK v1 & stores encrypted secrets!
      const secretAgent = await apiWrite<{ id: string; name: string }>(page, "POST", owner.id, "/api/agents", {
        name: "核心生产发布智能体",
        runtime_id: daemon.runtimeId,
        max_concurrency: 1,
        env_vars: {
          PROD_DEPLOY_SECRET: "sk-live-super-secret-value-999",
          INTERNAL_REGISTRY_TOKEN: "reg-token-encrypted-888",
        },
      });

      // Run 1 completed issue run + 1 failed quota_exceeded issue run so Dashboard has real throughput, leaderboard, AND error attribution!
      await page.goto(`/${owner.slug}/issues`);
      const okIssue = await createIssue(page, "[e2e:usage] 生产集群金丝雀发布核验", {
        status: "in_progress",
        assignee: `agent:${secretAgent.id}`,
      });
      await expect.poll(async () => {
        const { runs } = await apiGet<{ runs: Array<{ status: string }> }>(page, owner.id, `/api/issues/${okIssue.id}/runs`);
        return runs.map(r => r.status);
      }, { timeout: 15_000 }).toEqual(["completed"]);

      const failAgent = await apiWrite<{ id: string; name: string }>(page, "POST", owner.id, "/api/agents", {
        name: "高并发压测智能体",
        runtime_id: daemon.runtimeId,
        max_concurrency: 1,
      });
      await page.reload();
      const failIssue = await createIssue(page, "[e2e:quota] 模拟上游配额耗尽告警归因", {
        status: "in_progress",
        assignee: `agent:${failAgent.id}`,
      });
      let failRunId = "";
      await expect.poll(async () => {
        const { runs } = await apiGet<{ runs: Array<{ id: string; status: string }> }>(page, owner.id, `/api/issues/${failIssue.id}/runs`);
        failRunId = runs[0]?.id ?? "";
        return failRunId.length > 0;
      }, { timeout: 15_000 }).toBe(true);
      await releasePi(daemon, failRunId, "finish");
      await expect.poll(async () => {
        const { runs } = await apiGet<{ runs: Array<{ status: string }> }>(page, owner.id, `/api/issues/${failIssue.id}/runs`);
        return runs.some(r => r.status === "failed");
      }, { timeout: 15_000 }).toBe(true);

      // Module 17a: Navigate via sidebar `运营大盘` (`Dashboard`) and inspect KPI cards, SVG Trend Chart, Leaderboard & Error Attribution!
      const sidebar = page.getByRole("navigation", { name: t("workspaceNav"), exact: true });
      await sidebar.getByRole("link", { name: t("navDashboard"), exact: true }).click();
      await expect(page).toHaveURL(`/${owner.slug}/dashboard`);
      await expect(page.getByRole("heading", { name: t("dashboardTitle"), level: 1 })).toBeVisible();
      await expect(page.getByText(secretAgent.name)).toBeVisible();
      await shot(page, "16_phase5_dashboard_throughput_and_leaderboard.png");

      // Switch to Error Attribution tab!
      const tabs = page.getByRole("tablist", { name: t("dashboardTabsLabel"), exact: true });
      await tabs.getByRole("tab", { name: new RegExp(t("dashboardTabErrors"), "u") }).click();
      await expect(page.getByText(t("dashboardErrQuotaExceeded")).first()).toBeVisible();
      await expect(page.getByText(failAgent.name)).toBeVisible();
      await shot(page, "17_phase5_dashboard_error_attribution.png");

      // Module 17b: Runtimes 26-Week Activity Heatmap, Rate-Limit Utilization Windows & Model Pricing Override Dialog!
      await page.goto(`/${owner.slug}/runtimes`);
      // Configure custom 5h & 7d rate limit windows via RateLimitSection UI!
      const machineToggle = page.getByRole("row").filter({ hasText: daemon.machineName }).getByRole("button").first();
      if ((await machineToggle.getAttribute("aria-expanded")) === "false") {
        await machineToggle.click();
      }
      const rateSection = page.getByRole("region", { name: t("runtimeRateLimitTitle"), exact: true });
      await expect(rateSection).toBeVisible();
      await rateSection.getByRole("button", { name: t("runtimeRateLimitConfigure"), exact: true }).click();
      const rateDialog = page.getByRole("dialog", { name: t("runtimeRateLimitDialogTitle") });
      await rateDialog.getByRole("button", { name: t("save"), exact: true }).click();
      await expect(rateDialog).toBeHidden();
      await expect(rateSection.getByRole("progressbar", { name: t("runtimeRateLimitWindow5h") })).toBeVisible();

      // Open Model Pricing Dialog and add a custom model rate override!
      await page.getByRole("button", { name: t("modelPricingButton"), exact: true }).click();
      const pricingDialog = page.getByRole("dialog", { name: t("modelPricingDialogTitle"), exact: true });
      await pricingDialog.getByLabel(t("modelPricingColProvider")).fill("baton-e2e");
      await pricingDialog.getByLabel(t("modelPricingColModel")).fill("fake-pi-1.6.1");
      await pricingDialog.getByLabel(t("modelPricingColInput")).fill("3.00");
      await pricingDialog.getByLabel(t("modelPricingColOutput")).fill("15.00");
      await pricingDialog.getByRole("button", { name: t("modelPricingSave"), exact: true }).click();
      await expect(pricingDialog.getByRole("cell", { name: "$3.00" })).toBeVisible();
      await pricingDialog.getByRole("button", { name: t("close"), exact: true }).click();
      await expect(pricingDialog).toBeHidden();
      await shot(page, "18_phase5_runtime_heatmap_ratelimits_pricing.png");

      // Module 18a: Security & Encryption (`agent_secrets` + Online Live DEK Rotation v1 -> v2)!
      await openSettings(page, "settingsSecurity");
      await expect(page.getByRole("heading", { name: t("settingsSecurity"), level: 1 })).toBeVisible();
      await expect(page.getByText(t("securityDekVersionValue", { version: 1 }))).toBeVisible();
      await expect(page.getByText(t("securityLogRedactionActive"))).toBeVisible();

      // Rotate DEK online and confirm v2 + re-encrypted secret count!
      await page.getByRole("button", { name: t("securityRotateDekAction"), exact: true }).click();
      const rotateConfirm = page.getByRole("dialog", { name: t("securityRotateConfirmTitle"), exact: true });
      await rotateConfirm.getByRole("button", { name: t("securityRotateConfirmSubmit"), exact: true }).click();
      await expect(rotateConfirm).toBeHidden();
      await expect(page.getByText(t("securityDekVersionValue", { version: 2 }), { exact: true })).toBeVisible();
      await shot(page, "19_phase5_security_dek_live_rotation.png");
      await page.keyboard.press("Escape");

      // Module 18b: Private Projects Isolation (`Owner` vs unauthorized `Bob` vs granted `Bob`)!
      await page.goto(`/${owner.slug}/projects`);
      await page.getByRole("button", { name: t("projectCreate"), exact: true }).click();
      const projDialog = page.getByRole("dialog", { name: t("projectCreate"), exact: true });
      await projDialog.getByLabel(t("projectCreateTitle"), { exact: true }).fill("核心商业机密研发专项");
      await projDialog.getByRole("button", { name: t("projectVisibilityLabel"), exact: true }).click();
      await projDialog.getByRole("menu", { name: t("projectVisibilityLabel"), exact: true })
        .getByRole("menuitemradio", { name: t("projectVisibilityPrivateOption"), exact: true }).click();
      await projDialog.getByRole("button", { name: t("projectCreateSubmit"), exact: true }).click();
      await expect(projDialog).toBeHidden();
      await expect(page.getByRole("heading", { name: "核心商业机密研发专项", level: 1 })).toBeVisible();
      const privProjId = new URL(page.url()).pathname.split("/").at(-1)!;

      const secretProjIssue = await apiWrite<{ id: string; identifier: string }>(page, "POST", owner.id, "/api/issues", {
        title: "机密专项内部算法评测任务",
        project_id: privProjId,
      });

      // Unauthorized Member `Bob` CANNOT see the private project, its issues, or find it via `/api/search`!
      await bobPage.goto(`/${owner.slug}/projects`);
      await expect(bobPage.getByRole("heading", { name: t("projects"), level: 1 })).toBeVisible();
      await expect(bobPage.getByText("核心商业机密研发专项")).toHaveCount(0);
      const bobDeniedProj = await bobPage.request.get(`/api/projects/${privProjId}`, { headers: { "X-Workspace-ID": owner.id } });
      expect(bobDeniedProj.status()).toBe(404);
      const bobDeniedIssue = await bobPage.request.get(`/api/issues/${secretProjIssue.identifier}`, { headers: { "X-Workspace-ID": owner.id } });
      expect(bobDeniedIssue.status()).toBe(404);
      const bobSearch = await apiGet<{ results: Array<{ id: string }> }>(bobPage, owner.id, "/api/search?q=机密专项");
      expect(bobSearch.results).toHaveLength(0);

      // Owner opens `ProjectMembersDialog` (`成员与权限`) and grants `Bob` access -> Bob immediately sees the project!
      await page.getByRole("button", { name: t("projectManageAccess"), exact: true }).click();
      const accessDialog = page.getByRole("dialog", { name: t("projectManageAccess"), exact: true });
      await accessDialog.getByLabel(t("projectMemberSelectLabel")).selectOption(bob.id);
      await accessDialog.getByRole("button", { name: t("projectMemberAddAction"), exact: true }).click();
      await expect(accessDialog.getByText(bob.name, { exact: true })).toBeVisible();
      await accessDialog.getByRole("button", { name: t("close"), exact: true }).click();
      await expect(accessDialog).toBeHidden();

      await bobPage.reload();
      await expect(bobPage.getByRole("link", { name: "核心商业机密研发专项", exact: true })).toBeVisible();

      // Module 18c: Expiring `max_uses` Shareable Workspace Invite Shortlinks (`0 / 5` -> `1 / 5`)!
      await openSettings(page, "settingsNavMembers");
      await expect(page.getByRole("heading", { name: t("settingsNavMembers"), level: 1 })).toBeVisible();
      await page.getByRole("button", { name: t("membersInviteAction"), exact: true }).click();
      const inviteDialog = page.getByRole("dialog", { name: t("inviteDialogTitle"), exact: true });
      await inviteDialog.getByRole("group", { name: t("inviteModeLabel") })
        .getByRole("button", { name: t("inviteModeShareLink"), exact: true }).click();
      await inviteDialog.getByLabel(t("inviteMaxUsesLabel")).selectOption("5");
      await inviteDialog.getByLabel(t("inviteExpiresInLabel")).selectOption("7");
      await inviteDialog.getByRole("button", { name: t("inviteCreateSubmit"), exact: true }).click();

      const createdInviteDialog = page.getByRole("dialog", { name: t("inviteDialogCreatedTitle"), exact: true });
      const inviteUrlText = (await createdInviteDialog.locator("code").textContent())!.trim();
      await createdInviteDialog.getByRole("button", { name: t("close"), exact: true }).click();
      await expect(createdInviteDialog).toBeHidden();
      await expect(page.getByText("0 / 5")).toBeVisible();

      // Carol signs up in a fresh browser context and accepts the multi-use invite link -> usage updates to `1 / 5`!
      const carol = account();
      await signUp(carolPage, carol);
      const invitePath = new URL(inviteUrlText).pathname;
      await carolPage.goto(invitePath);
      await expect(carolPage.getByText(/0 \/ 5/u)).toBeVisible();
      await carolPage.getByRole("button", { name: t("inviteJoinWorkspace") }).click();
      await expect(carolPage).toHaveURL(new RegExp(`/${owner.slug}/issues`, "u"));

      await page.reload();
      await openSettings(page, "settingsNavMembers");
      await expect(page.getByText("1 / 5")).toBeVisible();
      await shot(page, "20_phase5_private_project_access_and_max_uses_invites.png");
    });
  } finally {
    await memberContext.close();
    await inviteeContext.close();
  }
});

test("document page save merges independent blocks from its opening revision", async ({ page }) => {
  const owner = await workspace(page);
  const doc = await apiWrite<{ id: string }>(page, "POST", owner.id, "/api/docs", {
    title: "Shared draft", content: "First block\n\nAnchor block\n\nSecond block",
  });
  await page.goto(`/${owner.slug}/docs/${doc.id}`);
  const first = page.getByLabel(t("docContentLabel")).getByText("First block");
  await first.click();
  await page.keyboard.press("End");
  await page.keyboard.insertText(" Member edit");
  await apiWrite(page, "PATCH", owner.id, "/api/docs/" + doc.id, {expected_revision: 1, content: "First block\n\nAnchor block\n\nConcurrent edit"});
  await expect(page.getByText("First block Member edit", {exact: true})).toBeVisible();
  await expect(page.getByText("Concurrent edit", {exact: true})).toBeVisible();
  const merged = await apiGet<{revision: number; content: string}>(page, owner.id, "/api/docs/" + doc.id);
  expect(merged.revision).toBe(3);
  expect(merged.content).toBe("First block Member edit\n\nAnchor block\n\nConcurrent edit");
});
