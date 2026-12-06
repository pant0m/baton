import { expect, test } from "@playwright/test";
import { readFile } from "node:fs/promises";
import { t } from "../packages/views/i18n";
import { releasePi, withDaemon } from "./support/daemon";
import { workspace, write } from "./support/work";

test("built-in Chief of Staff, unified chat @/ mentions, squad brief preview, and About You profile work end to end", async ({ page }) => {
  const owner = await workspace(page);

  // 1. Seed a project, squad, issue, and skill so @ and / popovers have all entity categories.
  const projectRes = await write(page, "POST", "/api/projects", owner.id, { name: "Baton Core" });
  expect(projectRes.status()).toBe(201);
  const project = await projectRes.json() as { id: string };

  const issueRes = await write(page, "POST", "/api/issues", owner.id, {
    title: "设计统一提及浮层",
    project_id: project.id,
  });
  expect(issueRes.status()).toBe(201);

  const skillRes = await write(page, "POST", "/api/skills", owner.id, {
    name: "team-architect",
    description: "Plan cross-stack squads",
    content: "# Team Architect\nDesign clean squads.",
  });
  expect(skillRes.status()).toBe(201);

  const agentsRes = await page.request.get("/api/agents", { headers: { "X-Workspace-ID": owner.id } });
  expect(agentsRes.status()).toBe(200);
  const { agents } = await agentsRes.json() as { agents: { id: string; name: string; is_chief_of_staff: boolean }[] };
  const chief = agents.find(agent => agent.is_chief_of_staff);
  expect(chief).toBeDefined();

  // Chief of Staff can be archived and restored cleanly without creating duplicates.
  const archiveChief = await write(page, "POST", `/api/agents/${chief!.id}/archive`, owner.id);
  expect(archiveChief.status()).toBe(200);
  const restoreChief = await write(page, "POST", `/api/agents/${chief!.id}/restore`, owner.id);
  expect(restoreChief.status()).toBe(200);

  const backendAgentRes = await write(page, "POST", "/api/agents", owner.id, {
    name: "Go 后端工程师",
    description: "负责服务端接口",
  });
  expect(backendAgentRes.status()).toBe(201);
  const backendAgent = await backendAgentRes.json() as { id: string };

  const squadRes = await write(page, "POST", "/api/squads", owner.id, {
    name: "核心研发小队",
    description: "跨端研发协作",
    instructions: "先对齐接口契约再并行实现。",
    mode: "leader_dispatch",
    leader_agent_id: chief!.id,
    members: [{ member_type: "agent", member_id: backendAgent.id, role: "Go 后端" }],
  });
  expect(squadRes.status()).toBe(201);
  const { squad } = await squadRes.json() as { squad: { id: string } };

  // 2. Open Quick Chat drawer -> Chief of Staff quick-start card -> 3 starter cards -> @ and / popovers.
  await page.goto(`/${owner.slug}/issues`);
  await page.getByRole("region", { name: t("shellBarLabel") }).getByRole("button", { name: t("quickChatNew"), exact: true }).click();
  const drawer = page.getByRole("region", { name: t("quickChatTitle"), exact: true });
  await expect(drawer).toBeVisible();
  await expect(drawer.getByText(chief!.name).first()).toBeVisible();
  await drawer.getByRole("button", { name: t("quickChatChiefStart"), exact: true }).click();

  await expect(drawer.getByText(t("chatChiefOpening", { name: chief!.name }), { exact: true })).toBeVisible();
  await expect(drawer.getByText(t("chatChiefStarterBoardTitle"), { exact: true })).toBeVisible();
  await expect(drawer.getByText(t("chatChiefStarterTaskTitle"), { exact: true })).toBeVisible();
  await expect(drawer.getByText(t("chatChiefStarterDigestTitle"), { exact: true })).toBeVisible();
  const composer = drawer.getByLabel(t("chatComposerLabel"), { exact: true });
  await composer.fill("@");
  const mentionList = drawer.getByRole("listbox");
  await expect(mentionList).toBeVisible();
  await expect(mentionList.getByRole("option", { name: /Go 后端工程师/ })).toBeVisible();
  await expect(mentionList.getByRole("option", { name: /核心研发小队/ })).toBeVisible();
  await expect(mentionList.getByRole("option", { name: /Baton Core/ })).toBeVisible();
  await expect(mentionList.getByRole("option", { name: /设计统一提及浮层/ })).toBeVisible();

  await composer.fill("/");
  await expect(mentionList.getByRole("option", { name: /team-architect/ })).toBeVisible();
  await mentionList.getByRole("option", { name: /team-architect/ }).click();
  await expect(drawer.getByText("/team-architect")).toBeVisible();

  // 3. Squad detail page shows "成员实际会收到什么" compiled prompt preview and switches members.
  await page.goto(`/${owner.slug}/squads/${squad.id}`);
  await expect(page.getByRole("heading", { name: t("squadBriefPreviewTitle"), exact: true })).toBeVisible();
  await expect(page.getByText("Rules (leader_dispatch):")).toBeVisible();
  await page.getByRole("tab", { name: /Go 后端工程师/ }).click();
  await expect(page.getByText("Return Rule (leader_dispatch):")).toBeVisible();

  // 4. Profile settings saves and reloads "关于你" (About You).
  await page.goto(`/${owner.slug}/settings/profile`);
  const aboutMe = page.getByLabel(t("profileAboutMe"), { exact: true });
  await aboutMe.fill("常用 Go + Next.js，禁止自动 git push。");
  await page.getByRole("button", { name: t("save"), exact: true }).click();
  await expect(page.getByText(t("saved"), { exact: true })).toBeVisible();

  await page.reload();
  await expect(page.getByLabel(t("profileAboutMe"), { exact: true })).toHaveValue("常用 Go + Next.js，禁止自动 git push。");
});

test("an imported skill is requested by the slash picker for one chat turn", async ({ page }) => {
  const owner = await workspace(page);
  const csrf = (await page.context().cookies(page.url())).find(cookie => cookie.name === "baton_csrf");
  if (!csrf) throw new Error("Missing CSRF cookie");
  const imported = await page.request.post("/api/skills/import/upload", {
    headers: { "X-Workspace-ID": owner.id, "X-CSRF-Token": csrf.value },
    multipart: {
      files: {
        name: "SKILL.md", mimeType: "text/markdown",
        buffer: await readFile(new URL("../skills/brainstorming/SKILL.md", import.meta.url)),
      },
      paths: "SKILL.md",
    },
  });
  expect(imported.status()).toBe(201);

  await withDaemon(page, owner.id, async daemon => {
    const createdAgent = await write(page, "POST", "/api/agents", owner.id, { name: "Brainstorming partner", runtime_id: daemon.runtimeId });
    expect(createdAgent.status()).toBe(201);
    const agent = await createdAgent.json() as { id: string };
    const createdChat = await write(page, "POST", "/api/chats", owner.id, { agent_id: agent.id });
    expect(createdChat.status()).toBe(201);
    const { chat } = await createdChat.json() as { chat: { id: string } };
    const path = `/api/chats/${chat.id}`;
    await page.goto(`/${owner.slug}/chats/${chat.id}`);

    const composer = page.getByLabel(t("chatComposerLabel"), { exact: true });
    const stop = page.getByRole("button", { name: t("chatStop"), exact: true });
    await composer.fill("Start the private conversation");
    await composer.press("Enter");
    await expect(page.getByText(/^Streaming the first reply\./u)).toBeVisible();
    await page.getByRole("radio", { name: t("chatBusySteer"), exact: true }).check();
    const live = await page.request.get(path, { headers: { "X-Workspace-ID": owner.id } });
    expect(live.status()).toBe(200);
    const { active_run: activeRun } = await live.json() as { active_run: { id: string } };

    await composer.fill("Help plan the rollout /brainstorming");
    const picker = page.getByRole("listbox", { name: t("composerSkillListLabel") });
    await picker.getByRole("option", { name: /\/brainstorming/u }).click();
    const queued = page.waitForResponse(response => new URL(response.url()).pathname === `${path}/messages` && response.request().method() === "POST");
    await composer.press("Enter");
    const submission = await queued;
    expect(submission.status()).toBe(201);
    expect(submission.request().postDataJSON()).toMatchObject({ busy_action: "queue", skill_slug: "brainstorming" });
    await releasePi(daemon, activeRun.id, "finish");
    await expect(page.getByText("Loaded the imported brainstorming skill for this turn. Its command is /brainstorming.")).toBeVisible();
    await expect(stop).toBeHidden();

    await composer.fill("> /brainstorming");
    await expect(picker).toBeHidden();
    await composer.press("Enter");
    await expect(page.getByText("Quoted text stayed literal.", { exact: true })).toBeVisible();
    await expect(stop).toBeHidden();
  });
});
