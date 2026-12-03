import { paths } from "@baton/core";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { t } from "../i18n";
import { click, fill, workspace } from "../test-support";
import { CodeSettingsPage } from "./code-settings-page";
import { failure, library, mountSettings } from "./settings-test-support";

const timestamp = "2026-11-30T08:00:00Z";
const githubLoginHint = "这里只表示能不能用 GitHub 账号登录 Baton，由服务器管理员配置。读写代码用执行端本机的 Git 凭据，自动提 PR 用执行端环境里的 GITHUB_TOKEN 或 GH_TOKEN，这两件事都和这一项无关。";

async function expectGitHubLoginStatus(status: string) {
  expect(await screen.findByText(status, { exact: true })).toBeTruthy();
  expect(screen.getByText("GitHub 账号登录")).toBeTruthy();
  expect(screen.getByText(githubLoginHint)).toBeTruthy();
}

function makeCodeSettings(overrides: Record<string, unknown> = {}) {
  return {
    pr_sidebar_enabled: true,
    auto_link_pr: true,
    add_co_authored_by: false,
    on_pr_merged_status_key: "done",
    github_oauth_configured: true,
    ...overrides,
  };
}

function makeProject(id: string, name: string, icon = "") {
  return {
    id, name, icon, description: "", status: "in_progress", priority: "none", lead: null,
    start_date: null, target_date: null, workflow_id: "default", uses_default: true,
    creator: { type: "member", id: "alice" }, created_at: timestamp, updated_at: timestamp,
    progress: { done: 0, total: 0, cancelled: 0, percent: 0 },
  };
}

test("CodeSettingsPage shows enabled GitHub sign-in, lists and adds repositories, and updates PR sync settings", async () => {
  let codeSettings = makeCodeSettings();
  const projects = [makeProject("proj-1", "Backend", "🦊")];
  let repositories: Record<string, unknown>[] = [];

  const { writes } = mountSettings(<CodeSettingsPage />, (path, method, body) => {
    const input = (body ?? {}) as Record<string, unknown>;
    if (path === "/api/workspace/code-settings" && method === "GET") {
      return Response.json({ code_settings: codeSettings });
    }
    if (path === "/api/workspace/code-settings" && method === "PATCH") {
      codeSettings = { ...codeSettings, ...input };
      return Response.json({ code_settings: codeSettings });
    }
    if (path === "/api/workspace/repositories" && method === "GET") {
      return Response.json({ repositories });
    }
    if (path === "/api/statuses" && method === "GET") {
      return Response.json({ statuses: library });
    }
    if (path === "/api/projects" && method === "GET") {
      return Response.json({ projects });
    }
    if (path === "/api/runtimes" && method === "GET") {
      return Response.json({ runtimes: [] });
    }
    if (path === "/api/projects/proj-1/resources" && method === "POST") {
      const created = {
        id: "res-1",
        project_id: "proj-1",
        kind: input.kind,
        label: input.label ?? "",
        position: 0,
        ref: input.ref,
        created_by: "alice",
        created_at: timestamp,
        updated_at: timestamp,
      };
      repositories = [{
        id: "res-1",
        project_id: "proj-1",
        project_name: "Backend",
        project_icon: "🦊",
        kind: input.kind,
        label: input.label ?? "",
        ref: input.ref,
        created_at: timestamp,
      }];
      return Response.json(created, { status: 201 });
    }
    return failure("not_found", 404);
  });

  await expectGitHubLoginStatus("已启用");
  expect(screen.getByText(t("codeReposEmpty"))).toBeTruthy();

  // Add a Git repository from the workspace code settings dialog.
  click(t("codeReposAdd"));
  const dialog = within(await screen.findByRole("dialog", { name: t("codeReposAdd") }));
  fill(t("projectRepositoryUrl"), "not a url");
  fireEvent.click(dialog.getByRole("button", { name: t("projectAdd") }));
  expect(dialog.getByText(t("projectRepositoryUrlInvalid"))).toBeTruthy();

  fill(t("projectRepositoryUrl"), "https://github.com/acme/backend.git");
  fireEvent.click(dialog.getByRole("button", { name: t("projectAdd") }));

  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(await screen.findByText("https://github.com/acme/backend.git")).toBeTruthy();
  expect(screen.getByText(t("codeRepoKindGit"))).toBeTruthy();
  const projectLink = screen.getByRole("link", { name: "Backend" });
  expect(projectLink.getAttribute("href")).toBe(paths.project(workspace.slug, "proj-1"));

  // Toggle Co-authored-by switch and change PR merged status.
  const coAuthorSwitch = screen.getByRole<HTMLInputElement>("switch", { name: t("codeCoAuthoredByLabel") });
  expect(coAuthorSwitch.checked).toBe(false);
  fireEvent.click(coAuthorSwitch);
  await waitFor(() => expect(coAuthorSwitch.checked).toBe(true));
  expect(screen.getByText(t("saved"))).toBeTruthy();

  const statusSelect = screen.getByLabelText<HTMLSelectElement>(t("codeOnPrMergedLabel"));
  expect(statusSelect.value).toBe("done");
  fireEvent.change(statusSelect, { target: { value: "" } });
  await waitFor(() => expect(statusSelect.value).toBe(""));

  expect(writes).toEqual([
    {
      path: "/api/projects/proj-1/resources",
      method: "POST",
      body: {
        kind: "repository",
        label: "backend",
        ref: { url: "https://github.com/acme/backend.git" },
      },
    },
    {
      path: "/api/workspace/code-settings",
      method: "PATCH",
      body: { add_co_authored_by: true },
    },
    {
      path: "/api/workspace/code-settings",
      method: "PATCH",
      body: { on_pr_merged_status_key: "" },
    },
  ]);
});

test("non-admin members see CodeSettingsPage in read-only mode when GitHub sign-in is disabled", async () => {
  const repos = [{
    id: "res-local",
    project_id: "proj-2",
    project_name: "Web",
    project_icon: "✨",
    kind: "local_directory",
    label: "Local Web",
    ref: { machine_id: "mac-1", path: "/work/web", mode: "in_place" },
    created_at: timestamp,
  }];

  mountSettings(<CodeSettingsPage />, path => {
    if (path === "/api/workspace/code-settings") {
      return Response.json({ code_settings: makeCodeSettings({ github_oauth_configured: false }) });
    }
    if (path === "/api/workspace/repositories") return Response.json({ repositories: repos });
    if (path === "/api/statuses") return Response.json({ statuses: library });
    if (path === "/api/projects") return Response.json({ projects: [] });
    return failure("not_found", 404);
  }, "member");

  expect(await screen.findByText(t("codeSettingsReadOnly"))).toBeTruthy();
  await expectGitHubLoginStatus("服务器未启用");
  expect(await screen.findByText(t("codeRepoKindLocal"))).toBeTruthy();
  expect(screen.getByText("/work/web")).toBeTruthy();
  expect(screen.queryByRole("button", { name: t("codeReposAdd") })).toBeNull();
  for (const sw of screen.getAllByRole<HTMLInputElement>("switch")) {
    expect(sw.disabled).toBe(true);
  }
  expect(screen.getByLabelText<HTMLSelectElement>(t("codeOnPrMergedLabel")).disabled).toBe(true);
  expect(screen.getByText(`${window.location.origin}/api/vcs/webhooks/${workspace.slug}`)).toBeTruthy();
  expect(screen.queryByLabelText(t("codeVcsWebhookSecretLabel"))).toBeNull();
});

test("CodeSettingsPage shows the GitHub sign-in label and status in English", async () => {
  const html = document.documentElement;
  const originalLanguage = html.lang;
  html.lang = "en";

  try {
    mountSettings(<CodeSettingsPage />, path => {
      if (path === "/api/workspace/code-settings") return Response.json({ code_settings: makeCodeSettings() });
      if (path === "/api/workspace/repositories") return Response.json({ repositories: [] });
      if (path === "/api/statuses") return Response.json({ statuses: library });
      if (path === "/api/projects") return Response.json({ projects: [] });
      return failure("not_found", 404);
    });

    expect(await screen.findByText("Enabled", { exact: true })).toBeTruthy();
    expect(screen.getByText("GitHub sign-in")).toBeTruthy();
  } finally {
    html.lang = originalLanguage;
  }
});

test("CodeSettingsPage shows inbound VCS webhook URL and lets admins set and rotate the webhook secret", async () => {
  let codeSettings = makeCodeSettings({ vcs_webhook_secret_configured: false });

  const { writes } = mountSettings(<CodeSettingsPage />, (path, method, body) => {
    const input = (body ?? {}) as Record<string, unknown>;
    if (path === "/api/workspace/code-settings" && method === "GET") {
      return Response.json({ code_settings: codeSettings });
    }
    if (path === "/api/workspace/code-settings" && method === "PATCH") {
      codeSettings = {
        ...codeSettings,
        ...(typeof input.vcs_webhook_secret === "string" && input.vcs_webhook_secret
          ? { vcs_webhook_secret_configured: true }
          : {}),
      };
      return Response.json({ code_settings: codeSettings });
    }
    if (path === "/api/workspace/repositories" && method === "GET") return Response.json({ repositories: [] });
    if (path === "/api/statuses" && method === "GET") return Response.json({ statuses: library });
    if (path === "/api/projects" && method === "GET") return Response.json({ projects: [] });
    return failure("not_found", 404);
  });

  expect(await screen.findByText(t("codeVcsWebhookSecretUnset"))).toBeTruthy();
  expect(screen.getByText(`${window.location.origin}/api/vcs/webhooks/${workspace.slug}`)).toBeTruthy();
  expect(screen.getByRole("button", { name: t("codeVcsWebhookCopyUrl") })).toBeTruthy();

  // Submitting blank secret shows validation error.
  click(t("codeVcsWebhookSecretSave"));
  expect(screen.getByText(t("codeVcsWebhookSecretRequired"))).toBeTruthy();

  fill(t("codeVcsWebhookSecretLabel"), "whsec_top_secret");
  click(t("codeVcsWebhookSecretSave"));

  expect(await screen.findByText(t("codeVcsWebhookSecretActive"))).toBeTruthy();
  expect(screen.getByRole("button", { name: t("codeVcsWebhookSecretRotate") })).toBeTruthy();
  expect(screen.getByLabelText<HTMLInputElement>(t("codeVcsWebhookSecretLabel")).value).toBe("");
  expect(writes).toEqual([
    {
      path: "/api/workspace/code-settings",
      method: "PATCH",
      body: { vcs_webhook_secret: "whsec_top_secret" },
    },
  ]);
});

test("desktop uses the signed-in server for the inbound VCS webhook", async () => {
  const writeText = vi.fn().mockResolvedValue(undefined);
  const clipboard = Object.getOwnPropertyDescriptor(navigator, "clipboard");
  Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
  vi.stubGlobal("batonDesktop", {
    getState: async () => ({ serverUrl: "https://baton.example.test/" }),
    subscribe: () => () => {},
  });
  try {
    mountSettings(<CodeSettingsPage />, path => {
      if (path === "/api/workspace/code-settings") return Response.json({ code_settings: makeCodeSettings() });
      if (path === "/api/workspace/repositories") return Response.json({ repositories: [] });
      if (path === "/api/statuses") return Response.json({ statuses: library });
      if (path === "/api/projects") return Response.json({ projects: [] });
      return failure("not_found", 404);
    });
    const url = `https://baton.example.test/api/vcs/webhooks/${workspace.slug}`;
    expect(await screen.findByText(url)).toBeTruthy();
    click(t("codeVcsWebhookCopyUrl"));
    await waitFor(() => expect(writeText).toHaveBeenCalledWith(url));
  } finally {
    vi.unstubAllGlobals();
    if (clipboard) Object.defineProperty(navigator, "clipboard", clipboard);
    else Reflect.deleteProperty(navigator, "clipboard");
  }
});
