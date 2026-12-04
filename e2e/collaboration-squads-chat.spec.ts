import { expect, test as base, type Locator, type Page } from "@playwright/test";
import { chatDraftStorageKey } from "../packages/core/chats/draft-store";
import { t } from "../packages/views/i18n";
import { releasePi, withDaemon, type TestDaemon } from "./support/daemon";
import { expectDialogReachableAcrossViewports } from "./support/layout";
import { joinAsMember } from "./support/member";
import { webUrl } from "./support/ports";
import { observeRealtime } from "./support/realtime";
import { closeSettings, openSettings } from "./support/settings";
import { chooseIssueProperty, createIssue, issueLink, workspace, write } from "./support/work";

type Run = { id: string; agent_id: string; squad_id: string | null; status: string; steerable: boolean; trigger_kind: string; run_mode: string };
type ChatDetail = { active_run: Run | null; queued_runs: Run[]; messages: { body: string }[]; pending_draft_recovery: { run_id: string; body: string } | null };
const button = (root: Page | Locator, name: string) => root.getByRole("button", { name, exact: true });
const label = (root: Page | Locator, name: string) => root.getByLabel(name, { exact: true });
const idFromUrl = (page: Page) => new URL(page.url()).pathname.split("/").at(-1)!;
const mentionAgent = "Release reviewer";
const escapeRegExp = (value: string) => value.replace(/[.*+?^${}()|[\]\\]/gu, "\\$&");

const test = base.extend<{ stack: { owner: Awaited<ReturnType<typeof workspace>>; daemon: TestDaemon } }>({
  stack: async ({ page, context }, use) => {
    await context.route(url => url.origin !== webUrl, route => route.abort());
    const owner = await workspace(page);
    await withDaemon(page, owner.id, daemon => use({ owner, daemon }));
  },
});

test.describe.configure({ timeout: 90_000 });
test.use({ actionTimeout: 10_000 });

async function createAgent(page: Page, workspaceId: string, daemon: TestDaemon, name: string) {
  const response = await write(page, "POST", "/api/agents", workspaceId, {
    name, runtime_id: daemon.runtimeId, instructions: "Review release work.", max_concurrency: 1,
  });
  expect(response.status()).toBe(201);
  const agent: { id: string; name: string } = await response.json();
  return agent;
}

async function get<T>(page: Page, workspaceId: string, path: string): Promise<T> {
  const response = await page.request.get(path, { headers: { "X-Workspace-ID": workspaceId } });
  expect(response.status(), path).toBe(200);
  return response.json();
}

async function issueRuns(page: Page, workspaceId: string, issueId: string) {
  return (await get<{ runs: Run[] }>(page, workspaceId, `/api/issues/${issueId}/runs`)).runs;
}

async function steerableRun(page: Page, workspaceId: string, issueId: string, runId?: string) {
  let run: Run | undefined;
  await expect.poll(async () => {
    run = (await issueRuns(page, workspaceId, issueId)).find(row => row.status === "running" && row.steerable && (!runId || row.id === runId));
    return run?.id;
  }, { timeout: 15_000 }).toBeDefined();
  return run!;
}

function documentNavigations(page: Page) {
  const navigations: string[] = [];
  page.on("request", request => {
    if (request.isNavigationRequest() && request.frame() === page.mainFrame()) navigations.push(request.url());
  });
  return navigations;
}

async function mention(page: Page, agent: string, text: string, note = false) {
  const editor = label(page, t("issueCommentBody"));
  await editor.fill(text + " @");
  // The option label gains live workload (" · 执行中 1") while the agent is busy.
  const name = new RegExp(`^${escapeRegExp(`${agent} ${t("mentionAgent")}`)}(?: · |$)`, "u");
  await page.getByRole("option", { name }).click();
  // The editor shows the mention by name; the canonical link is only in the submitted comment.
  await expect(editor).toHaveValue(`${text} @${agent} `);
  if (note) {
    await button(page, `${agent} · ${t("commentRecipientStart")}`).click();
    const menu = page.getByRole("menu").filter({ has: page.getByRole("menuitemradio", { name: t("commentRecipientNoStart") }) });
    await menu.getByRole("menuitemradio", { name: t("commentRecipientNoStart"), exact: true }).click();
    const posted = page.waitForResponse(response => response.request().method() === "POST" &&
      new URL(response.url()).pathname.endsWith("/comments"));
    await button(page, t("issueSend")).click();
    const response = await posted;
    expect(response.status()).toBe(201);
    expect(await response.json()).toMatchObject({ comment: { is_note: true }, triggered_runs: [] });
    return;
  }
  await button(page, t("issueSend")).click();
}

test("a custom workflow hands off between agents and suppresses self-runs and backlog runs", async ({ page, stack }) => {
  const { owner, daemon } = stack;
  const preparer = await createAgent(page, owner.id, daemon, "Release preparer");
  const reviewer = await createAgent(page, owner.id, daemon, mentionAgent);
  const settings = await openSettings(page, "workflows");
  await settings.getByRole("link", { name: t("workflowNew"), exact: true }).click();
  await label(page, t("workflowName")).fill("Release handoff");
  await page.getByRole("checkbox", { name: t("statusBacklog"), exact: true }).check();
  for (const [step, agent, instructions] of [
    [t("statusInProgress"), preparer, "Prepare the release."],
    [t("statusInReview"), reviewer, "Approve the release."],
    [t("statusTodo"), reviewer, "Track approved releases."],
  ] as const) {
    await page.getByRole("checkbox", { name: step, exact: true }).check();
    const group = page.getByRole("group", { name: step, exact: true });
    await label(group, t("workflowHandoff")).selectOption(`agent:${agent.id}`);
    await label(group, t("workflowInstructions")).fill(instructions);
  }
  const preparation = page.getByRole("group", { name: t("statusInProgress"), exact: true });
  await label(preparation, t("workflowNext")).selectOption("in_review");
  await button(page, t("save")).click();
  await expect(page.getByRole("link", { name: "Release handoff", exact: true })).toBeVisible();
  await closeSettings(page);
  await page.getByRole("link", { name: t("projects"), exact: true }).click();
  await button(page, t("projectCreate")).click();
  const create = page.getByRole("dialog");
  await label(create, t("projectCreateTitle")).fill("Launch");
  await button(create, t("projectCreateSubmit")).click();
  await expect(page.getByRole("heading", { name: "Launch", exact: true })).toBeVisible();
  const project = idFromUrl(page);
  await label(page, t("workflows")).selectOption({ label: "Release handoff" });
  await expect(label(page, t("workflows"))).toBeEnabled();

  const socket = await observeRealtime(page);
  await page.goto(`/${owner.slug}/issues`);
  await socket.connected();
  const navigations = documentNavigations(page);
  const backlogTitle = "[e2e:workflow] Unplanned release";
  const backlog = await createIssue(page, backlogTitle, { project, status: "backlog", assignee: `agent:${preparer.id}` });
  await issueLink(page, backlogTitle).click();
  await mention(page, reviewer.name, "Keep this in backlog");
  await expect(page.getByRole("article").filter({ hasText: "Keep this in backlog" })).toBeVisible();
  expect(await issueRuns(page, owner.id, backlog.id)).toEqual([]);
  await page.getByRole("navigation", { name: t("workspaceNav") })
    .getByRole("link", { name: t("issues"), exact: true }).click();

  const title = "[e2e:workflow] Prepare and review";
  const issue = await createIssue(page, title, { project, status: "in_progress" });
  await issueLink(page, title).click();
  const first = await steerableRun(page, owner.id, issue.id);
  expect(first).toMatchObject({ agent_id: preparer.id, trigger_kind: "workflow", run_mode: "rpc" });
  await expect(page.getByText("/note Prepare the release.", { exact: true })).toBeVisible();
  await expect(button(page, t("issueAssignee"))).toHaveText(preparer.name);
  await releasePi(daemon, first.id, "finish");

  await expect(page.getByText("/note Approve the release.", { exact: true })).toBeVisible();
  await expect(button(page, t("issueStatus"))).toHaveText(t("statusTodo"));
  await expect(button(page, t("issueAssignee"))).toHaveText(reviewer.name);
  await expect.poll(() => issueRuns(page, owner.id, issue.id)).toMatchObject([
    { agent_id: reviewer.id, trigger_kind: "workflow", status: "completed" },
    { id: first.id, status: "completed" },
  ]);
  expect(await issueRuns(page, owner.id, backlog.id)).toEqual([]);
  expect(navigations).toEqual([]);
});

test("comment mentions coalesce and offer all four busy-run actions", async ({ page, stack, context }) => {
  const { owner, daemon } = stack;
  const agent = await createAgent(page, owner.id, daemon, mentionAgent);
  const title = "[e2e:busy] Review customer notes";
  const issue = await createIssue(page, title, { status: "todo", assignee: "none" });
  const socket = await observeRealtime(page);
  await page.goto(`/${owner.slug}/issues/${issue.identifier}`);
  await socket.connected();
  const navigations = documentNavigations(page);
  await mention(page, agent.name, "/note Keep this private to the thread");
  await expect(page.getByRole("article").filter({ hasText: "/note Keep this private to the thread" })).toBeVisible();
  await mention(page, agent.name, "One more note", true);
  await expect(page.getByRole("article").filter({ hasText: "One more note" }).getByText(t("issueCommentNote"), { exact: true })).toBeVisible();
  expect(await issueRuns(page, owner.id, issue.id)).toEqual([]);

  await mention(page, agent.name, "Hold initial reply");
  const first = await steerableRun(page, owner.id, issue.id);
  expect(first).toMatchObject({ agent_id: agent.id, trigger_kind: "mention", run_mode: "rpc" });
  await expect(button(page, `${agent.name} · ${t("commentRecipientBusy")}`)).toBeVisible();
  await expect(page.getByRole("region", { name: t("runLogs"), exact: true }).getByText(`Hold initial reply @${agent.name}`, { exact: true })).toBeVisible();
  const logs = await context.newPage();
  const logSocket = await observeRealtime(logs);
  await logs.goto(`/${owner.slug}/runs/${first.id}`);
  await logSocket.connected();
  const logNavigations = documentNavigations(logs);

  async function commentWhileBusy(text: string, action: "busyRunSteer" | "busyRunQueue" | "busyRunIgnore" | "busyRunRestart") {
    await mention(page, agent.name, text);
    const dialog = page.getByRole("dialog", { name: t("busyRunTitle"), exact: true });
    await expect(dialog.getByRole("radio")).toHaveCount(4);
    await dialog.getByRole("radio", { name: t(action), exact: true }).check();
    const posted = page.waitForResponse(response => response.request().method() === "POST" &&
      new URL(response.url()).pathname === `/api/issues/${issue.id}/comments`);
    await button(dialog, t("busyRunConfirm")).click();
    expect((await posted).status()).toBe(201);
    await expect(dialog).toBeHidden();
    await expect(page.getByRole("article").filter({ hasText: text })).toBeVisible();
  }

  await commentWhileBusy("Use the new summary", "busyRunSteer");
  await expect(logs.getByText(/Steered:.*Use the new summary/su)).toBeVisible();
  const steeredInput = logs.getByRole("listitem").filter({ hasText: "Use the new summary" });
  await expect(steeredInput.getByText(t("runInputDelivered"), { exact: true })).toBeVisible();
  await commentWhileBusy("A comment without a new run", "busyRunIgnore");
  expect(await issueRuns(page, owner.id, issue.id)).toMatchObject([{ id: first.id, status: "running" }]);

  await commentWhileBusy("Hold queued follow-up", "busyRunQueue");
  await commentWhileBusy("Also verify the checklist", "busyRunQueue");
  const runs = await issueRuns(page, owner.id, issue.id);
  expect(runs).toMatchObject([
    { status: "queued", trigger_kind: "followup" },
    { id: first.id, status: "running" },
  ]);
  const second = runs[0]!;
  await releasePi(daemon, first.id, "finish");
  await steerableRun(page, owner.id, issue.id, second.id);
  const followupLogs = await context.newPage();
  await followupLogs.goto(`/${owner.slug}/runs/${second.id}`);
  await expect(followupLogs.getByText(/Hold queued follow-up.*Also verify the checklist/su).first()).toBeVisible();
  await commentWhileBusy("Restart with the final brief", "busyRunRestart");
  await expect(page.getByText(/\/note Processed:.*Restart with the final brief/su)).toBeVisible();
  await expect.poll(() => issueRuns(page, owner.id, issue.id)).toMatchObject([
    { status: "completed", trigger_kind: "restart" },
    { id: second.id, status: "cancelled" },
    { id: first.id, status: "completed" },
  ]);
  expect(navigations).toEqual([]);
  expect(logNavigations).toEqual([]);
});

test("a squad leader dispatches to a member, receives the result, and inherits work on archive", async ({ page, stack, context }) => {
  const { owner, daemon } = stack;
  const leader = await createAgent(page, owner.id, daemon, "Squad lead");
  const reviewer = await createAgent(page, owner.id, daemon, "Squad reviewer");
  await page.goto(`/${owner.slug}/squads`);
  await button(page, t("squadCreate")).click();
  const form = page.getByRole("dialog", { name: t("squadCreate"), exact: true });
  await label(form, t("squadName")).fill("Release squad");
  await expect(form.getByRole("radio", { name: new RegExp(t("squadModeLeaderDispatch"), "u") })).toBeChecked();
  await label(form, t("squadLeader")).selectOption(leader.id);
  await label(form, t("squadMemberSelect")).selectOption(`agent:${reviewer.id}`);
  await button(form, t("squadMemberAdd")).click();
  await label(form, t("squadMemberRoleNamed", { name: reviewer.name })).fill("Check the artifact");
  await expectDialogReachableAcrossViewports(page, form, [
    label(form, t("squadLeader")),
    label(form, t("squadMemberRoleNamed", { name: reviewer.name })),
    button(form, t("squadMemberAdd")),
  ]);
  await button(form, t("save")).click();
  await expect(page.getByRole("heading", { name: "Release squad", exact: true })).toBeVisible();
  const squadUrl = page.url();
  const squad = idFromUrl(page);
  await page.getByRole("navigation", { name: t("workspaceNav") })
    .getByRole("link", { name: t("issues"), exact: true }).click();
  const title = "[e2e:squad] Verify the artifact";
  const issue = await createIssue(page, title, { status: "in_progress", assignee: "none" });
  const socket = await observeRealtime(page);
  await page.goto(`/${owner.slug}/issues/${issue.identifier}`);
  await socket.connected();
  const navigations = documentNavigations(page);
  await chooseIssueProperty(page, "issueAssignee", t("squadOptionLabel", { name: "Release squad" }));
  await button(page.getByRole("dialog"), t("issueAssignAndStart")).click();
  const first = await steerableRun(page, owner.id, issue.id);
  expect(first).toMatchObject({ agent_id: leader.id, squad_id: squad });
  await releasePi(daemon, first.id, "finish");

  await expect(page.getByRole("article").filter({ hasText: "Verify the release" })).toContainText(reviewer.name);
  await expect(page.getByRole("article").filter({ hasText: "The artifact is verified." })).toContainText(reviewer.name);
  await expect(page.getByRole("article").filter({ hasText: "The squad review is complete." })).toContainText(leader.name);
  await expect.poll(() => issueRuns(page, owner.id, issue.id)).toMatchObject([
    { agent_id: leader.id, squad_id: squad, trigger_kind: "squad_handoff", status: "completed" },
    { agent_id: reviewer.id, squad_id: squad, trigger_kind: "squad_dispatch", status: "completed" },
    { id: first.id, status: "completed" },
  ]);
  const beforeArchive = await issueRuns(page, owner.id, issue.id);
  const settings = await context.newPage();
  await settings.goto(squadUrl);
  await button(settings, t("squadArchive")).click();
  const confirm = t("squadConfirmArchive");
  await button(settings.getByRole("dialog", { name: confirm, exact: true }), confirm).click();
  await expect(settings.getByText(t("squadArchiveSuccess", { issues: 1, steps: 0 }), { exact: true })).toBeVisible();
  await expect(button(page, t("issueAssignee"))).toHaveText(leader.name);
  expect(await issueRuns(page, owner.id, issue.id)).toEqual(beforeArchive);
  expect(navigations).toEqual([]);
});

test("private chat streams and steers, resumes its session, recovers a stopped draft, and supports archival", async ({ page, stack, browser, baseURL }) => {
  const { owner, daemon } = stack;
  const agent = await createAgent(page, owner.id, daemon, "Private reviewer");
  const { user } = await (await page.request.get("/api/me")).json() as { user: { id: string; name: string } };
  const socket = await observeRealtime(page);
  await page.goto(`/${owner.slug}/chats`);
  await socket.connected();
  const navigations = documentNavigations(page);

  const title = "Private release review";
  await button(page, t("chatNew")).click();
  await button(page, t("chatQuickPickerAdvanced")).click();
  const form = page.getByRole("dialog", { name: t("chatCreateTitle"), exact: true });
  await form.getByRole("radio", { name: new RegExp(agent.name, "u") }).check();
  await expect(form.getByText(t("chatPrivacyNotice", { machine: daemon.machineName, owner: user.name }), { exact: true })).toBeVisible();
  await label(form, t("chatCreateTitleLabel")).fill(title);
  await button(form, t("chatCreateSubmit")).click();
  await expect(page.getByRole("heading", { name: title, exact: true })).toBeVisible();
  const chatId = idFromUrl(page);
  const path = `/api/chats/${chatId}`;
  const detail = () => get<ChatDetail>(page, owner.id, path);
  const editor = label(page, t("chatComposerLabel"));
  const send = async (message: string) => {
    await editor.fill(message);
    await button(page, t("chatSend")).click();
    await expect(editor).toHaveValue("");
  };

  const readerContext = await browser.newContext({ baseURL });
  try {
    const reader = await readerContext.newPage();
    await joinAsMember(reader, owner);
    await send("Start the private conversation");
    await expect(page.getByText(/^Streaming the first reply\./u)).toBeVisible();
    const steer = page.getByRole("radio", { name: t("chatBusySteer"), exact: true });
    await expect(steer).toBeEnabled();
    const first = (await detail()).active_run!;
    expect(first).toMatchObject({ run_mode: "rpc", steerable: true });

    const events = `${path}/runs/${first.id}/events`;
    for (const endpoint of [path, events, `/api/runs/${first.id}`]) {
      expect((await reader.request.get(endpoint, { headers: { "X-Workspace-ID": owner.id } })).status(), endpoint).toBe(404);
    }
    expect((await page.request.get(events, { headers: { "X-Workspace-ID": owner.id } })).status()).toBe(200);
    expect(await get(reader, owner.id, "/api/chats")).toMatchObject({ chats: [] });

    await steer.check();
    await send("Focus on costs\u2028and timing\u2029please");
    await expect(page.getByText(/Steered:.*Focus on costs.*and timing.*please/su)).toBeVisible();
    expect((await detail()).active_run?.id).toBe(first.id);
    expect((await detail()).queued_runs).toEqual([]);
    await releasePi(daemon, first.id, "finish");
    await expect(button(page, t("chatStop"))).toBeHidden();
    const firstReply = page.getByText(/Streaming the first reply.*Steered:.*Focus on costs/su);
    await expect(firstReply).toBeVisible();
    await expect(firstReply).not.toContainText("baton-followups");

    await send("Resume the private conversation");
    await expect(page.getByText("Resumed the private conversation.", { exact: true })).toBeVisible();
    await expect(button(page, t("chatStop"))).toBeHidden();
    expect(navigations).toEqual([]);
  } finally {
    await readerContext.close();
  }

  const draft = "Save my unfinished draft";
  await send(draft);
  await expect(page.getByText(t("chatStreamClaimed"), { exact: true })).toBeVisible();
  const run = (await detail()).active_run!;
  const ack = `**${path}/draft-recovery/ack`;
  // Preserve the server recovery record until the browser reloads with an empty local draft.
  await page.route(ack, route => route.abort());
  await button(page, t("chatStop")).click();
  await expect(editor).toHaveValue(draft);
  await expect(button(page, t("chatDraftAckRetry"))).toBeVisible();
  const stopped = await detail();
  expect(stopped.pending_draft_recovery).toEqual({ run_id: run.id, body: draft });
  expect(stopped.messages).not.toContainEqual(expect.objectContaining({ body: draft }));
  const key = chatDraftStorageKey({ userId: user.id, workspaceId: owner.id, chatId });
  await page.evaluate(storageKey => localStorage.removeItem(storageKey), key);
  await page.unroute(ack);
  await page.reload();
  await expect(editor).toHaveValue(draft);
  await expect(page.getByText(t("chatDraftRecoveredNotice"), { exact: true })).toBeVisible();
  await expect.poll(async () => (await detail()).pending_draft_recovery).toBeNull();

  await page.getByRole("button", { name: t("chatMoreActions"), exact: true }).click();
  await page.getByRole("menuitem", { name: t("chatArchive"), exact: true }).click();
  await expect(page.getByText(t("chatArchivedBanner"), { exact: true })).toBeVisible();
  await button(page, t("chatRestore")).first().click();
  await expect(editor).toBeVisible();
  await page.getByRole("button", { name: t("chatMoreActions"), exact: true }).click();
  await page.getByRole("menuitem", { name: t("chatDelete"), exact: true }).click();
  const confirm = t("chatConfirmDelete");
  await button(page.getByRole("dialog", { name: confirm, exact: true }), confirm).click();
  await expect(page).toHaveURL(`/${owner.slug}/chats`);
  await expect(page.getByRole("link", { name: title, exact: true })).toHaveCount(0);
  expect((await page.request.get(path, { headers: { "X-Workspace-ID": owner.id } })).status()).toBe(404);
});
