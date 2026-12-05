import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { t } from "../i18n";
import { failure, mountSettings } from "../settings/settings-test-support";
import { activeAgent, click, fill, workspace } from "../test-support";
import { SkillDetailPage } from "./skill-detail-page";
import { SkillsPage } from "./skills-page";

const time = "2026-11-27T00:00:00Z";
const catalogue = "/api/skills";
const detail = `${catalogue}/skill-1`;
const githubUrl = "https://github.com/example/guide/tree/main/review";
const skill = {
  id: "skill-1", workspace_id: workspace.id, name: "review", description: "Review changes", content: "# Review",
  source_kind: "manual", source_url: "", source_ref: "", created_by: "alice", created_at: time, updated_at: time,
};
const file = { id: "file", rel_path: "docs/check.md", content: "Checklist", size_bytes: 9, created_at: time, updated_at: time };
const runtime = {
  id: "online", workspace_id: workspace.id, owner_user_id: "alice", machine_id: "machine", machine_name: "Desk",
  cli_kind: "claude", cli_version: "1", max_concurrency: 1, boot_id: "boot", generation: 1, last_heartbeat_at: time,
  created_at: time, updated_at: time, online: true,
};

async function waitForImportClose() {
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
}

function openImport(mode: "skillImportUpload" | "skillImportGitHub" | "skillImportRuntime") {
  click(t("skillImport"));
  expect(screen.getByText(t("skillTrustNotice"))).toBeTruthy();
  fireEvent.click(screen.getByRole("tab", { name: t(mode) }));
}

test("creates a manual skill through the catalogue form", async () => {
  let skills: typeof skill[] = [];
  const { writes } = mountSettings(<SkillsPage />, (path, method) => {
    if (path !== catalogue) return failure("unexpected", 500);
    if (method === "GET") return Response.json({ skills });
    skills = [skill];
    return Response.json({ ...skill, files: [] });
  });
  await screen.findByText(t("skillsEmpty"));
  click(t("skillCreate"));
  fill(t("skillName"), skill.name);
  fill(t("agentDescription"), skill.description);
  fill(t("skillContent"), skill.content);
  click(t("save"));
  expect((await screen.findByRole("link", { name: skill.name })).getAttribute("href")).toBe("/acme-inc/skills/skill-1");
  expect(screen.getByText(t("skillSourceManual"))).toBeTruthy();
  expect(writes).toEqual([{ path: catalogue, method: "POST", body: {
    name: skill.name, description: skill.description, content: skill.content,
  } }]);
});

test("edits skill content, adds, edits and deletes a supporting file, then confirms skill deletion", async () => {
  let current = { ...skill, files: [] as (typeof file)[] };
  const { writes, navigation, fetch } = mountSettings(<SkillDetailPage id={skill.id} />, (path, method, body) => {
    if (path === detail && method === "GET") return Response.json(current);
    if (path === detail && method === "PATCH") {
      current = { ...current, content: "# Revised" };
      return Response.json(current);
    }
    if (path === `${detail}/files` && method === "PUT") {
      const content = body && typeof body === "object" && "content" in body ? String(body.content) : "";
      current = { ...current, files: [{ ...file, content }] };
      return Response.json(current.files[0]);
    }
    if (path === `${detail}/files` && method === "DELETE") {
      current = { ...current, files: [] };
      return new Response(null, { status: 204 });
    }
    if (path === detail && method === "DELETE") return new Response(null, { status: 204 });
    return failure("unexpected", 500);
  });
  await screen.findByText(skill.content);
  click(t("skillEdit"));
  fill(t("skillContent"), "# Revised");
  click(t("save"));
  await screen.findByText("# Revised");
  await waitForImportClose();
  click(t("skillFileAdd"));
  fill(t("skillFilePath"), file.rel_path);
  fill(t("skillFileContent"), file.content);
  click(t("save"));
  await screen.findByText(file.rel_path);
  await waitForImportClose();
  click(t("skillFileEditNamed", { name: file.rel_path }));
  fill(t("skillFileContent"), "Revised checklist");
  click(t("save"));
  await waitForImportClose();
  click(t("skillFileDeleteNamed", { name: file.rel_path }));
  click(t("skillConfirmFileDelete"));
  await screen.findByText(t("skillFilesEmpty"));
  await waitForImportClose();
  click(t("skillDelete"));
  click(t("skillConfirmDelete"));
  await waitFor(() => expect(navigation.push).toHaveBeenCalledWith("/acme-inc/skills"));
  expect(writes.map(({ method, body }) => [method, body])).toEqual([
    ["PATCH", { content: "# Revised" }],
    ["PUT", { rel_path: file.rel_path, content: file.content, create_only: true }],
    ["PUT", { rel_path: file.rel_path, content: "Revised checklist" }],
    ["DELETE", undefined],
    ["DELETE", undefined],
  ]);
  const deletion = fetch.mock.calls.find(([url, options]) => String(url).includes("/files?") && options?.method === "DELETE");
  expect(new URL(String(deletion?.[0])).searchParams.get("path")).toBe(file.rel_path);
});

test.each(["zip", "folder", "files"] as const)("uploads %s with the correct multipart fields", async kind => {
  const { fetch } = mountSettings(<SkillsPage />, (path, method) => {
    if (path === catalogue) return Response.json({ skills: [] });
    if (path === `${catalogue}/import/upload` && method === "POST") return Response.json({ action: "created", skill: { ...skill, files: [] } });
    return failure("unexpected", 500);
  });
  openImport("skillImportUpload");
  const entry = new File(["guide"], kind === "zip" ? "guide.zip" : "SKILL.md");
  const other = new File(["checks"], "checks.txt");
  if (kind === "folder") {
    Object.defineProperty(entry, "webkitRelativePath", { value: "review/SKILL.md" });
    Object.defineProperty(other, "webkitRelativePath", { value: "review/docs/checks.txt" });
  }
  fireEvent.change(screen.getByLabelText(t(kind === "folder" ? "skillUploadFolder" : "skillUploadFiles")), {
    target: { files: kind === "zip" ? [entry] : [entry, other] },
  });
  click(t("skillImportSubmit"));
  await waitForImportClose();
  const call = fetch.mock.calls.find(([url]) => String(url).endsWith("/import/upload"));
  const body = call?.[1]?.body;
  expect(body).toBeInstanceOf(FormData);
  if (!(body instanceof FormData)) throw new Error("Expected multipart request");
  expect(body.get("on_conflict")).toBe("abort");
  if (kind === "zip") expect(body.get("archive")).toBe(entry);
  else {
    expect(body.getAll("files")).toEqual([entry, other]);
    expect(body.getAll("paths")).toEqual(kind === "folder" ? ["review/SKILL.md", "review/docs/checks.txt"] : ["SKILL.md", "checks.txt"]);
  }
});

test.each([
  ["overwrite", "skillConflictOverwrite"], ["rename", "skillConflictRename"], ["skip", "skillConflictSkip"], ["abort", "skillConflictAbort"],
] as const)("GitHub import starts with abort and handles the %s conflict choice", async (policy, label) => {
  let attempts = 0;
  const { writes } = mountSettings(<SkillsPage />, (path, method) => {
    if (path === catalogue) return Response.json({ skills: [] });
    if (path === `${catalogue}/import/github` && method === "POST") {
      if (++attempts === 1) return failure("skill_name_conflict");
      return Response.json(policy === "skip" ? { action: "skipped", existing_id: skill.id } : { action: "created", skill: { ...skill, files: [] } });
    }
    return failure("unexpected", 500);
  });
  openImport("skillImportGitHub");
  fireEvent.change(screen.getByRole("textbox", { name: t("skillGitHubUrl") }), { target: { value: githubUrl } });
  click(t("skillImportSubmit"));
  await screen.findByRole("heading", { name: t("skillConflictTitle") });
  click(t(label));
  await waitForImportClose();
  expect(writes.map(write => write.body)).toEqual([
    { url: githubUrl, on_conflict: "abort" },
    ...(policy === "abort" ? [] : [{ url: githubUrl, on_conflict: policy }]),
  ]);
});

test("GitHub import curated preset fills the URL input, marks aria-pressed, and submits cleanly", async () => {
  const { writes } = mountSettings(<SkillsPage />, (path, method) => {
    if (path === catalogue) return Response.json({ skills: [] });
    if (path === `${catalogue}/import/github` && method === "POST") {
      return Response.json({ action: "created", skill: { ...skill, name: "gemini-frontend-design", files: [] } });
    }
    return failure("unexpected", 500);
  });
  openImport("skillImportGitHub");
  const presetsGroup = screen.getByRole("region", { name: t("skillGitHubPresets") });
  const presetBtn = within(presetsGroup).getByRole("button", { name: /gemini-frontend-design/u });
  expect(presetBtn.getAttribute("aria-pressed")).toBe("false");

  fireEvent.click(presetBtn);
  expect(presetBtn.getAttribute("aria-pressed")).toBe("true");
  const urlInput = screen.getByRole("textbox", { name: t("skillGitHubUrl") }) as HTMLInputElement;
  expect(urlInput.value).toBe("https://github.com/google-gemini/demolab/tree/main/skills/gemini-frontend-design");

  click(t("skillImportSubmit"));
  await waitForImportClose();
  expect(writes).toEqual([{
    path: `${catalogue}/import/github`,
    method: "POST",
    body: {
      url: "https://github.com/google-gemini/demolab/tree/main/skills/gemini-frontend-design",
      on_conflict: "abort",
    },
  }]);
});

test("shows GitHub origin and warns before refreshing the skill", async () => {
  let content = skill.content;
  const { writes } = mountSettings(<SkillDetailPage id={skill.id} />, (path) => {
    if (path === `${detail}/refresh`) content = "# Fresh";
    else if (path !== detail) return failure("unexpected", 500);
    return Response.json({ ...skill, content, source_kind: "github", source_url: githubUrl, source_ref: "main", files: [] });
  });
  await screen.findByText(githubUrl);
  expect(screen.getByText("main")).toBeTruthy();
  click(t("skillRefresh"));
  expect(screen.getByText(t("skillRefreshWarning"))).toBeTruthy();
  expect(writes).toEqual([]);
  click(t("skillConfirmRefresh"));
  await screen.findByText("# Fresh");
  expect(writes).toEqual([{ path: `${detail}/refresh`, method: "POST", body: undefined }]);
});

test("scans the chosen online runtime and resolves a conflict for one candidate without rerunning completed copies", async () => {
  let conflicted = false;
  const { writes } = mountSettings(<SkillsPage />, (path, method, body) => {
    if (path === catalogue) return Response.json({ skills: [] });
    if (path === "/api/runtimes") return Response.json({ runtimes: [runtime, { ...runtime, id: "offline", online: false }] });
    if (path === "/api/runtimes/online/local-skills") return Response.json({
      skills: ["alpha", "beta", "gamma"].map(name => ({
        candidate_id: `candidate-${name}`, name, description: `About ${name}`, file_count: 3, total_bytes: 15,
      })),
    });
    if (path === `${catalogue}/import/runtime` && method === "POST") {
      if (body && typeof body === "object" && "candidate_id" in body && body.candidate_id === "candidate-beta" && !conflicted) {
        conflicted = true;
        return failure("skill_name_conflict");
      }
      return Response.json({ action: "created", skill: { ...skill, files: [] } });
    }
    return failure("unexpected", 500);
  });
  openImport("skillImportRuntime");
  await screen.findByRole("combobox", { name: t("skillRuntimeSelect") });
  expect(screen.queryByRole("option", { name: /offline/u })).toBeNull();
  expect(screen.getByRole("option", { name: t("skillRuntimeOption", { name: "Desk", cli: "Claude Code" }) })).toBeTruthy();
  fill(t("skillRuntimeSelect"), runtime.id);
  await screen.findByText("About alpha");
  expect(screen.getAllByText(t("skillRuntimeSize", { count: 3, bytes: 15 }))).toHaveLength(3);
  for (const name of ["alpha", "beta", "gamma"]) fireEvent.click(screen.getByRole("checkbox", { name: new RegExp(name, "u") }));
  click(t("skillImportSubmit"));
  await screen.findByText(t("skillImportProcessed", { count: 1 }));
  click(t("skillConflictOverwrite"));
  await waitForImportClose();
  expect(writes.map(write => write.body)).toEqual([
    { runtime_id: runtime.id, candidate_id: "candidate-alpha", on_conflict: "abort" },
    { runtime_id: runtime.id, candidate_id: "candidate-beta", on_conflict: "abort" },
    { runtime_id: runtime.id, candidate_id: "candidate-beta", on_conflict: "overwrite" },
    { runtime_id: runtime.id, candidate_id: "candidate-gamma", on_conflict: "abort" },
  ]);
});

test("shows a hint when no execution runtime is online", async () => {
  mountSettings(<SkillsPage />, path => path === "/api/runtimes"
    ? Response.json({ runtimes: [{ ...runtime, online: false }] })
    : Response.json({ skills: [] }));
  openImport("skillImportRuntime");
  await screen.findByText(t("skillRuntimeOffline"));
  expect(screen.getByRole("button", { name: t("skillImportSubmit") })).toHaveProperty("disabled", true);
});

test("plain members can browse skill content and files with read-only controls", async () => {
  mountSettings(<><SkillsPage /><SkillDetailPage id={skill.id} /></>, path => path === catalogue ?
    Response.json({ skills: [skill] }) : Response.json({ ...skill, source_kind: "github", files: [file] }), "member");
  await screen.findByText(skill.content);
  expect(screen.getByText(file.rel_path)).toBeTruthy();
  expect(screen.getByRole("link", { name: skill.name })).toBeTruthy();
  for (const label of ["skillCreate", "skillImport", "skillEdit", "skillDelete", "skillRefresh", "skillFileAdd"] as const) {
    expect(screen.queryByRole("button", { name: t(label) })).toBeNull();
  }
  expect(screen.queryByRole("button", { name: t("skillFileEditNamed", { name: file.rel_path }) })).toBeNull();
  expect(screen.queryByRole("button", { name: t("skillFileDeleteNamed", { name: file.rel_path }) })).toBeNull();
});

test("skill edit preserves a concurrent body update", async () => {
  let current = { ...skill, files: [] };
  const { writes } = mountSettings(<SkillDetailPage id={skill.id} />, (path, method, body) => {
    if (path !== detail) return failure("unexpected", 500);
    if (method === "PATCH" && body && typeof body === "object") current = { ...current, ...body };
    return Response.json(current);
  });
  await screen.findByText(skill.content);
  click(t("skillEdit"));
  current = { ...current, content: "# Written by another admin" };
  fill(t("agentDescription"), "New description");
  click(t("save"));
  await screen.findByText(current.content);
  expect(writes).toEqual([{ method: "PATCH", path: detail, body: { description: "New description" } }]);
});

test("add file surfaces a server-side conflict without overwriting the file", async () => {
  const { writes } = mountSettings(<SkillDetailPage id={skill.id} />, (_, method) =>
    method === "GET" ? Response.json({ ...skill, files: [] }) : failure("skill_file_exists"));
  await screen.findByText(skill.content);
  click(t("skillFileAdd"));
  fill(t("skillFilePath"), file.rel_path);
  fill(t("skillFileContent"), file.content);
  click(t("save"));
  await screen.findByText(t("skillFileDuplicate"));
  expect(writes[0]?.body).toEqual({ rel_path: file.rel_path, content: file.content, create_only: true });
});

test("skill form validates name and description before sending a request", async () => {
  const { writes } = mountSettings(<SkillsPage />, () => Response.json({ skills: [] }));
  await screen.findByText(t("skillsEmpty"));
  click(t("skillCreate"));
  fill(t("skillName"), "Bad_Name");
  fill(t("skillContent"), "# Review");
  click(t("save"));
  expect(screen.getByText(t("skillNameInvalid"))).toBeTruthy();
  expect(screen.getByText(t("skillDescriptionInvalid"))).toBeTruthy();
  fill(t("skillName"), "review");
  fill(t("agentDescription"), "x".repeat(1025));
  click(t("save"));
  expect(screen.getByText(t("skillDescriptionInvalid"))).toBeTruthy();
  expect(writes).toEqual([]);
});

test("changing an imported CRLF skill description preserves a concurrent body edit", async () => {
  const imported = {
    ...skill, source_kind: "upload", files: [],
    content: "---\r\nname: review\r\n---\r\nLine 1\r\nLine 2\r\n",
  };
  let current = imported;
  const { writes } = mountSettings(<SkillDetailPage id={skill.id} />, (path, method, body) => {
    if (path === detail && method === "GET") return Response.json(current);
    if (path === detail && method === "PATCH" && body && typeof body === "object") {
      current = { ...current, ...body };
      return Response.json(current);
    }
    return failure("unexpected", 500);
  });
  await screen.findByRole("button", { name: t("skillEdit") });
  click(t("skillEdit"));
  expect(screen.getByLabelText(t("skillContent"))).toHaveProperty("value", imported.content.replace(/\r/g, ""));
  current = { ...current, content: "Saved elsewhere" };
  fill(t("agentDescription"), "New description");
  click(t("save"));
  await waitForImportClose();
  expect(writes).toEqual([{ path: detail, method: "PATCH", body: { description: "New description" } }]);
  expect(screen.getByText("Saved elsewhere")).toBeTruthy();
});

test("the catalogue filters skills by search text and source", async () => {
  const github = { ...skill, id: "skill-2", name: "deploy", description: "Ship a release", source_kind: "github" };
  const runtimeCopy = { ...skill, id: "skill-3", name: "triage", description: "Sort incoming bugs", source_kind: "runtime" };
  mountSettings(<SkillsPage />, () => Response.json({ skills: [skill, github, runtimeCopy] }), "member");
  const list = await screen.findByRole("list", { name: t("skills") });
  const names = () => within(list).getAllByRole("link").map(link => link.textContent);
  expect(names()).toEqual(["review", "deploy", "triage"]);

  const filter = within(screen.getByRole("group", { name: t("skillSourceFilter") }));
  expect(filter.getAllByRole("button").map(option => option.textContent)).toEqual([
    `${t("skillSourceAll")}3`, `${t("skillSourceManual")}1`, `${t("skillSourceGitHub")}1`, `${t("skillSourceRuntime")}1`,
  ]);
  fireEvent.click(filter.getByRole("button", { name: new RegExp(t("skillSourceGitHub"), "u") }));
  expect(names()).toEqual(["deploy"]);
  fireEvent.click(filter.getByRole("button", { name: new RegExp(t("skillSourceAll"), "u") }));

  fireEvent.change(screen.getByRole("searchbox", { name: t("skillSearchLabel") }), { target: { value: "BUGS" } });
  expect(names()).toEqual(["triage"]);
  fireEvent.change(screen.getByRole("searchbox", { name: t("skillSearchLabel") }), { target: { value: "nothing" } });
  expect(screen.getByText(t("skillSearchEmpty"))).toBeTruthy();
  expect(screen.queryByRole("list", { name: t("skills") })).toBeNull();
});

test("a single-source catalogue offers search without a source filter", async () => {
  mountSettings(<SkillsPage />, () => Response.json({ skills: [skill] }), "member");
  await screen.findByRole("link", { name: skill.name });
  expect(screen.getByRole("searchbox", { name: t("skillSearchLabel") })).toBeTruthy();
  expect(screen.queryByRole("group", { name: t("skillSourceFilter") })).toBeNull();
});

test("displays autoBind badge in list and detail, supports SkillForm checkbox, and toggles autoBind inline for managers", async () => {
  const autoSkill = { ...skill, id: "skill-auto", name: "team-standards", auto_bind: true };
  let current = { ...skill, auto_bind: false, files: [] };
  const listView = mountSettings(<SkillsPage />, (path, method, body) => {
    if (path !== catalogue) return failure("unexpected", 500);
    if (method === "GET") return Response.json({ skills: [skill, autoSkill] });
    const created = { ...skill, id: "skill-created", ...(body as object), files: [] };
    return Response.json(created, { status: 201 });
  });

  const list = await screen.findByRole("list", { name: t("skills") });
  const autoRow = within(list).getByRole("link", { name: autoSkill.name }).closest("li")!;
  const regularRow = within(list).getByRole("link", { name: skill.name }).closest("li")!;
  expect(within(autoRow).getByText(t("skillAutoBindBadge"))).toBeTruthy();
  expect(within(regularRow).queryByText(t("skillAutoBindBadge"))).toBeNull();

  click(t("skillCreate"));
  fill(t("skillName"), "new-default");
  fill(t("agentDescription"), "Auto-bound to every new agent");
  fill(t("skillContent"), "# Default");
  fireEvent.click(screen.getByRole("checkbox", { name: new RegExp(t("skillAutoBindLabel"), "u") }));
  click(t("save"));
  await waitForImportClose();
  expect(listView.writes).toEqual([{
    path: catalogue,
    method: "POST",
    body: { name: "new-default", description: "Auto-bound to every new agent", content: "# Default", auto_bind: true },
  }]);
  listView.unmount();

  const detailView = mountSettings(<SkillDetailPage id={skill.id} />, (path, method, body) => {
    if (path === detail && method === "GET") return Response.json(current);
    if (path === detail && method === "PATCH" && body && typeof body === "object") {
      current = { ...current, ...body };
      return Response.json(current);
    }
    return failure("unexpected", 500);
  });

  await screen.findByText(skill.content);
  expect(screen.queryByText(t("skillAutoBindBadge"))).toBeNull();
  const toggle = screen.getByRole("switch", { name: t("skillAutoBindToggle") });
  expect(toggle).toHaveProperty("checked", false);
  fireEvent.click(toggle);
  await screen.findByText(t("skillAutoBindBadge"));
  expect(toggle).toHaveProperty("checked", true);
  expect(detailView.writes).toEqual([{ path: detail, method: "PATCH", body: { auto_bind: true } }]);
  detailView.unmount();

  // Plain members see the badge when enabled, but no toggle switch.
  mountSettings(<SkillDetailPage id={skill.id} />, () => Response.json({ ...current, auto_bind: true }), "member");
  await screen.findByText(t("skillAutoBindBadge"));
  expect(screen.queryByRole("switch", { name: t("skillAutoBindToggle") })).toBeNull();
});

test("runtime import shows source badges, filters by CLI source, and toggles select-all for visible candidates", async () => {
  const { writes } = mountSettings(<SkillsPage />, (path, method) => {
    if (path === catalogue) return Response.json({ skills: [] });
    if (path === "/api/runtimes") return Response.json({ runtimes: [runtime] });
    if (path === "/api/runtimes/online/local-skills") {
      return Response.json({
        skills: [
          { candidate_id: "c-claude", name: "claude-review", description: "Claude skill", file_count: 1, total_bytes: 10, source: "claude" },
          { candidate_id: "c-agents", name: "shared-lint", description: "Shared skill", file_count: 2, total_bytes: 20, source: "agents" },
          { candidate_id: "c-codex", name: "codex-fix", description: "Codex skill", file_count: 1, total_bytes: 12, source: "codex" },
        ],
      });
    }
    if (path === `${catalogue}/import/runtime` && method === "POST") {
      return Response.json({ action: "created", skill: { ...skill, files: [] } });
    }
    return failure("unexpected", 500);
  });

  openImport("skillImportRuntime");
  await screen.findByRole("combobox", { name: t("skillRuntimeSelect") });
  fill(t("skillRuntimeSelect"), runtime.id);
  await screen.findByText("claude-review");

  const dialog = within(screen.getByRole("dialog"));
  expect(dialog.getAllByText("Claude Code").length).toBeGreaterThanOrEqual(1);
  expect(dialog.getAllByText(t("skillLocalSourceAgents")).length).toBeGreaterThanOrEqual(1);
  expect(dialog.getAllByText("Codex").length).toBeGreaterThanOrEqual(1);

  const sourceFilter = within(dialog.getByRole("group", { name: t("skillLocalSourceFilter") }));
  expect(sourceFilter.getAllByRole("button").map(btn => btn.textContent)).toEqual([
    `${t("skillSourceAll")}3`, "Claude Code1", "Codex1", `${t("skillLocalSourceAgents")}1`,
  ]);

  // Select all visible candidates -> switches button to "取消全选", then unselects all.
  fireEvent.click(dialog.getByRole("button", { name: t("skillSelectAll") }));
  expect(dialog.getByRole("checkbox", { name: /claude-review/u })).toHaveProperty("checked", true);
  expect(dialog.getByRole("checkbox", { name: /shared-lint/u })).toHaveProperty("checked", true);
  expect(dialog.getByRole("checkbox", { name: /codex-fix/u })).toHaveProperty("checked", true);
  fireEvent.click(dialog.getByRole("button", { name: t("skillSelectNone") }));
  expect(dialog.getByRole("checkbox", { name: /claude-review/u })).toHaveProperty("checked", false);

  // Filter to Claude Code only and use Select All to batch-select just the filtered source.
  fireEvent.click(sourceFilter.getByRole("button", { name: /Claude Code/u }));
  expect(dialog.queryByText("codex-fix")).toBeNull();
  fireEvent.click(dialog.getByRole("button", { name: t("skillSelectAll") }));
  expect(dialog.getByRole("checkbox", { name: /claude-review/u })).toHaveProperty("checked", true);

  click(t("skillImportSubmit"));
  await waitForImportClose();
  expect(writes).toEqual([{
    path: `${catalogue}/import/runtime`,
    method: "POST",
    body: { runtime_id: runtime.id, candidate_id: "c-claude", on_conflict: "abort" },
  }]);
});

test("SkillsPage hides admin-only Chief-of-Staff empty-state shortcut from regular members", async () => {
  const { QuickChatProvider } = await import("../platform/quick-chat");
  mountSettings(
    <QuickChatProvider>
      <SkillsPage />
    </QuickChatProvider>,
    () => Response.json({ skills: [] }),
    "member",
  );
  expect(await screen.findByText(t("skillsEmptyTitle"))).toBeTruthy();
  expect(screen.queryByRole("button", { name: /^让.+帮你创建$/u })).toBeNull();
});

test("shows the version history of a skill, compares revisions and restores an earlier one", async () => {
  const hashes = { first: "a".repeat(64), second: "b".repeat(64) };
  const revision = (number: number, source: string, hash: string, author: { type: string; id: string }) => ({
    id: `rev-${number}`, revision: number, source_kind: source, name: skill.name, description: skill.description, file_count: 1,
    content_sha256: hash, created_by_type: author.type, created_by_id: author.id, created_at: time,
  });
  const snapshots: Record<string, { content: string; files: { rel_path: string; content: string }[] }> = {
    1: { content: "# Review\nStep one", files: [{ rel_path: file.rel_path, content: "Checklist" }] },
    2: { content: "# Review\nStep two", files: [{ rel_path: file.rel_path, content: "Checklist" }, { rel_path: "notes.md", content: "Notes" }] },
  };
  let revisions = [revision(2, "update", hashes.second, { type: "member", id: "alice" }), revision(1, "create", hashes.first, { type: "agent", id: "chief" })];
  let current = { ...skill, content: snapshots[2]!.content, files: [file, { ...file, id: "notes", rel_path: "notes.md", content: "Notes" }] };
  let currentHash = hashes.second;
  const { writes } = mountSettings(<SkillDetailPage id={skill.id} />, (path, method) => {
    if (path === detail && method === "GET") return Response.json(current);
    if (path === `${detail}/revisions`) return Response.json({ current_sha256: currentHash, revisions });
    const match = /\/revisions\/(\d+)(\/rollback)?$/u.exec(path);
    if (match && method === "GET") return Response.json({ ...revisions.find(item => item.revision === Number(match[1])), ...snapshots[match[1]!] });
    if (match?.[2] && method === "POST") {
      current = { ...current, content: snapshots[1]!.content, files: [file] };
      currentHash = hashes.first;
      revisions = [revision(3, "rollback", hashes.first, { type: "member", id: "alice" }), ...revisions];
      return Response.json(current);
    }
    if (path === "/api/members") return Response.json({ members: [{ user_id: "alice", name: "Alice Chen", email: "alice@example.test", role: "owner" }] });
    if (path === "/api/agents") return Response.json({ agents: [{ ...activeAgent, id: "chief", name: "Chief Bot" }] });
    return failure("unexpected", 500);
  });
  await screen.findByText(/Step two/u);
  click(t("skillHistoryTitle"));
  const dialog = within(await screen.findByRole("dialog", { name: t("skillHistoryTitle") }));
  const list = within(dialog.getByRole("complementary", { name: t("revisionListLabel") }));
  const latest = await list.findByRole("button", { name: /#2/u });
  expect(latest.getAttribute("aria-current")).toBe("true");
  expect(within(latest).getByText(t("revisionCurrentBadge"))).toBeTruthy();
  expect(within(latest).getByText(t("revisionSourceUpdate"))).toBeTruthy();
  expect(await list.findByText("Chief Bot")).toBeTruthy();

  const changes = within(dialog.getByRole("region", { name: t("revisionChangesLabel") }));
  expect(await changes.findByText(t("revisionComparePreviousCaption", { previous: 1, revision: 2 }))).toBeTruthy();
  const body = within(await changes.findByRole("region", { name: t("skillContent") }));
  expect(body.getByText("Step one").parentElement?.className).toContain("bg-danger-surface");
  expect(body.getByText("Step two").parentElement?.className).toContain("bg-success-surface");
  expect(within(changes.getByRole("region", { name: "notes.md" })).getByText(t("skillHistoryFileAdded"))).toBeTruthy();
  expect(changes.getByText(t("skillHistoryFilesUnchanged", { count: 1 }))).toBeTruthy();
  expect(dialog.queryByRole("button", { name: t("revisionRestore") })).toBeNull();

  fireEvent.click(list.getByRole("button", { name: /#1/u }));
  expect(await changes.findByText(t("revisionCompareFirstCaption"))).toBeTruthy();
  fireEvent.click(dialog.getByRole("button", { name: t("revisionCompareWithCurrent") }));
  expect(await changes.findByText(t("revisionCompareCurrentCaption", { revision: 1 }))).toBeTruthy();
  expect(within(await changes.findByRole("region", { name: "notes.md" })).getByText(t("skillHistoryFileDeleted"))).toBeTruthy();

  fireEvent.click(dialog.getByRole("button", { name: t("revisionRestore") }));
  const confirm = within(await screen.findByRole("dialog", { name: t("revisionRestoreConfirmTitle", { revision: 1 }) }));
  expect(confirm.getByText(t("skillHistoryRestoreBody", { revision: 1 }))).toBeTruthy();
  fireEvent.click(confirm.getByRole("button", { name: t("revisionRestore") }));
  await waitFor(() => expect(list.getByRole("button", { name: /#3/u }).getAttribute("aria-current")).toBe("true"));
  expect(screen.queryByRole("dialog", { name: t("revisionRestoreConfirmTitle", { revision: 1 }) })).toBeNull();
  expect(writes).toEqual([{ path: `${detail}/revisions/1/rollback`, method: "POST", body: undefined }]);
});

test("members can read version history but not restore", async () => {
  mountSettings(<SkillDetailPage id={skill.id} />, path => {
    if (path === detail) return Response.json({ ...skill, files: [] });
    if (path === `${detail}/revisions`) return Response.json({ current_sha256: "b".repeat(64), revisions: [{
      id: "rev-1", revision: 1, source_kind: "baseline", name: skill.name, description: skill.description, file_count: 0,
      content_sha256: "a".repeat(64), created_by_type: "member", created_by_id: "alice", created_at: time,
    }] });
    if (path === `${detail}/revisions/1`) return Response.json({ id: "rev-1", revision: 1, source_kind: "baseline", name: skill.name,
      description: skill.description, file_count: 0, content_sha256: "a".repeat(64), created_by_type: "member", created_by_id: "alice",
      created_at: time, content: "# Old", files: [] });
    if (path === "/api/members") return Response.json({ members: [] });
    if (path === "/api/agents") return Response.json({ agents: [] });
    return failure("unexpected", 500);
  }, "member");
  await screen.findByText(skill.content);
  expect(screen.queryByRole("button", { name: t("skillEdit") })).toBeNull();
  click(t("skillHistoryTitle"));
  const dialog = within(await screen.findByRole("dialog", { name: t("skillHistoryTitle") }));
  const list = within(dialog.getByRole("complementary", { name: t("revisionListLabel") }));
  expect(await list.findByText(t("revisionSourceBaseline"))).toBeTruthy();
  expect(await dialog.findByText("# Old")).toBeTruthy();
  expect(dialog.queryByRole("button", { name: t("revisionRestore") })).toBeNull();
});
