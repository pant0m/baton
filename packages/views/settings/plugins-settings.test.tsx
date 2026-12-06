import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { activateLanguage, t } from "../i18n";
import { click, workspace } from "../test-support";
import { PluginsSettingsPage } from "./plugins-settings-page";
import { failure, mountSettings } from "./settings-test-support";

const now = "2026-12-01T00:00:00Z";

const catalogTemplates = [
  {
    key: "code-review-harness",
    name: "code-review-harness",
    version: "1.0.0",
    description: "Multi-angle architecture & security code review harness",
    category: "harness",
    skill_count: 2,
    hook_count: 1,
    mcp_count: 0,
  },
  {
    key: "tdd-verification-gate",
    name: "tdd-verification-gate",
    version: "1.0.0",
    description: "Enforce TDD red-green verification before completion",
    category: "harness",
    skill_count: 1,
    hook_count: 2,
    mcp_count: 0,
    hooks_json: { hooks: { PreComplete: [{ matcher: "*", hooks: [{ type: "check", name: "tests", description: "Run unit tests" }] }] } },
  },
  {
    key: "security-audit-kit",
    name: "security-audit-kit",
    version: "1.0.0",
    description: "Static & dependency security audit checklist",
    category: "harness",
    skill_count: 1,
    hook_count: 1,
    mcp_count: 1,
  },
  {
    key: "release-checklist",
    name: "release-checklist",
    version: "1.0.0",
    description: "Release readiness and changelog verification kit",
    category: "harness",
    skill_count: 1,
    hook_count: 1,
    mcp_count: 0,
  },
];

function makePlugin(overrides: Record<string, unknown> = {}) {
  return {
    id: "plg-1",
    workspace_id: workspace.id,
    name: "code-review-harness",
    version: "1.0.0",
    description: "Multi-angle architecture & security code review harness",
    source_kind: "template",
    template_key: "code-review-harness",
    enabled: true,
    auto_bind: false,
    manifest_json: { name: "code-review-harness", version: "1.0.0" },
    hooks_json: { hooks: { Stop: [{ matcher: "*" }] } },
    mcp_json: {},
    file_count: 2,
    skill_count: 1,
    created_by: "alice",
    created_at: now,
    updated_at: now,
    ...overrides,
  };
}

test("PluginsSettingsPage manages installed plugins, 1-click template installs, JSON imports, and uninstalls", async () => {
  let plugins = [makePlugin()];

  const { writes } = mountSettings(<PluginsSettingsPage />, (path, method, body) => {
    const input = (body ?? {}) as Record<string, unknown>;
    if (path === "/api/plugins" && method === "GET") {
      return Response.json({ plugins });
    }
    if (path === "/api/plugins/catalog" && method === "GET") {
      return Response.json({ templates: catalogTemplates });
    }
    if (path === "/api/plugins/install-template" && method === "POST") {
      const tpl = catalogTemplates.find(item => item.key === input.template_key)!;
      const installed = makePlugin({
        id: `plg-${tpl.key}`,
        name: tpl.name,
        version: tpl.version,
        description: tpl.description,
        template_key: tpl.key,
        source_kind: "template",
        file_count: 3,
      });
      plugins = [...plugins, installed];
      return Response.json({ plugin: installed }, { status: 201 });
    }
    if (path === "/api/plugins" && method === "POST") {
      const created = makePlugin({
        id: "plg-custom",
        name: input.name,
        version: input.version ?? "0.2.0",
        description: input.description ?? "",
        source_kind: "manual",
        template_key: "",
        auto_bind: Boolean(input.auto_bind),
        hooks_json: input.hooks_json ?? {},
        mcp_json: input.mcp_json ?? {},
        file_count: Array.isArray(input.files) ? input.files.length : 1,
      });
      plugins = [...plugins, created];
      return Response.json({ plugin: created }, { status: 201 });
    }
    if (path.startsWith("/api/plugins/") && method === "PATCH") {
      const id = path.slice("/api/plugins/".length);
      plugins = plugins.map(item => (item.id === id ? { ...item, ...input } : item));
      return Response.json({ plugin: plugins.find(item => item.id === id) });
    }
    if (path.startsWith("/api/plugins/") && method === "DELETE") {
      const id = path.slice("/api/plugins/".length);
      plugins = plugins.filter(item => item.id !== id);
      return new Response(null, { status: 204 });
    }
    return failure("not_found", 404);
  });

  const installedList = await screen.findByRole("list", { name: t("pluginsInstalledTitle") });
  expect(within(installedList).getByText("code-review-harness")).toBeTruthy();
  expect(within(installedList).getByText("v1.0.0")).toBeTruthy();
  expect(within(installedList).getByText(t("pluginSourceTemplate"))).toBeTruthy();
  expect(within(installedList).getByText(t("pluginTemplateCapabilities", { skills: 1, hooks: 1, mcp: 0, pages: 0 }))).toBeTruthy();

  // Official template catalog shows already installed template disabled and allows 1-click install of another.
  const catalogList = screen.getByRole("list", { name: t("pluginsCatalogTitle") });
  expect(catalogList.children).toHaveLength(4);
  const reviewCard = within(catalogList).getByText("code-review-harness").closest("li")!;
  expect(within(reviewCard).getByRole("button", { name: t("pluginInstalledBadge") })).toHaveProperty("disabled", true);

  const tddCard = within(catalogList).getByText("tdd-verification-gate").closest("li")!;
  expect(within(tddCard).getByText(t("pluginHooksNoCommands"))).toBeTruthy();
  expect(within(within(tddCard).getByRole("list", { name: t("pluginHooksInstructions") })).getByText("Run unit tests")).toBeTruthy();
  fireEvent.click(within(tddCard).getByRole("button", { name: t("pluginInstallOneClick") }));
  await waitFor(() => expect(within(installedList).getByText("tdd-verification-gate")).toBeTruthy());

  // Toggle enabled & autoBind switches on installed plugin.
  const autoBindSwitch = within(installedList).getByRole<HTMLInputElement>("switch", {
    name: t("pluginToggleAutoBindNamed", { name: "code-review-harness" }),
  });
  fireEvent.click(autoBindSwitch);
  await waitFor(() => expect(autoBindSwitch.checked).toBe(true));

  // Import custom plugin via modal.
  click(t("pluginsImportButton"));
  const dialog = within(await screen.findByRole("dialog", { name: t("pluginsImportDialogTitle") }));
  fireEvent.change(dialog.getByLabelText(t("pluginsImportManifestLabel")), { target: { value: "not-json" } });
  fireEvent.click(dialog.getByRole("button", { name: t("pluginsImportSubmit") }));
  expect(dialog.getByText(t("pluginsImportManifestInvalid"))).toBeTruthy();

  fireEvent.change(dialog.getByLabelText(t("pluginsImportManifestLabel")), {
    target: { value: JSON.stringify({ name: "custom-guard", version: "0.2.0", description: "Custom rules" }) },
  });
  fireEvent.change(dialog.getByLabelText(t("pluginsImportSkillLabel")), {
    target: { value: "# Guard skill" },
  });
  fireEvent.change(dialog.getByLabelText(t("pluginsImportHooksLabel")), {
    target: { value: JSON.stringify({ PreComplete: [{ matcher: "*" }] }) },
  });
  fireEvent.change(dialog.getByLabelText(t("pluginsImportMcpLabel")), {
    target: { value: JSON.stringify({ mcpServers: { scanner: { command: "npx" } } }) },
  });
  fireEvent.click(dialog.getByRole("checkbox"));
  fireEvent.click(dialog.getByRole("button", { name: t("pluginsImportSubmit") }));

  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(await within(installedList).findByText("custom-guard")).toBeTruthy();
  expect(within(installedList).getByText(t("pluginSourceCustom"))).toBeTruthy();

  // Uninstall plugin with confirm dialog.
  fireEvent.click(within(installedList).getByRole("button", {
    name: t("pluginUninstallNamed", { name: "custom-guard" }),
  }));
  const confirm = within(await screen.findByRole("dialog", { name: t("pluginConfirmUninstall") }));
  fireEvent.click(confirm.getByRole("button", { name: t("pluginUninstall") }));
  await waitFor(() => expect(within(installedList).queryByText("custom-guard")).toBeNull());

  expect(writes.map(w => [w.method, w.path])).toEqual([
    ["POST", "/api/plugins/install-template"],
    ["PATCH", "/api/plugins/plg-1"],
    ["POST", "/api/plugins"],
    ["DELETE", "/api/plugins/plg-custom"],
  ]);
});

test("PluginsSettingsPage is read-only for regular workspace members", async () => {
  mountSettings(<PluginsSettingsPage />, path => {
    if (path === "/api/plugins") return Response.json({ plugins: [makePlugin()] });
    if (path === "/api/plugins/catalog") return Response.json({ templates: catalogTemplates });
    return failure("not_found", 404);
  }, "member");

  expect(await screen.findByText(t("pluginsReadOnly"))).toBeTruthy();
  expect((await screen.findAllByText("code-review-harness")).length).toBeGreaterThanOrEqual(1);
  expect(screen.queryByRole("button", { name: t("pluginsImportButton") })).toBeNull();
  expect(screen.queryByRole("button", { name: t("pluginsGitInstallButton") })).toBeNull();
  expect(screen.queryByRole("button", { name: t("pluginInstallOneClick") })).toBeNull();
  expect(screen.queryByRole("button", { name: t("pluginUninstallNamed", { name: "code-review-harness" }) })).toBeNull();
  for (const sw of screen.getAllByRole<HTMLInputElement>("switch")) {
    expect(sw.disabled).toBe(true);
  }
});

test("PluginsSettingsPage previews Git plugin, enforces MCP trust gate with expected_commit_sha on install and sync", async () => {
  let plugins = [
    makePlugin({
      id: "plg-git-nomcp",
      name: "clean-git-kit",
      version: "0.9.0",
      source_kind: "git",
      template_key: "",
      source_url: "https://github.com/acme/clean-git-kit",
      source_ref: "main",
      source_commit_sha: "111222333444555",
      mcp_json: {},
    }),
  ];

  const { writes } = mountSettings(<PluginsSettingsPage />, (path, method, body) => {
    const input = (body ?? {}) as Record<string, unknown>;
    if (path === "/api/plugins" && method === "GET") {
      return Response.json({ plugins });
    }
    if (path === "/api/plugins/catalog" && method === "GET") {
      return Response.json({ templates: [] });
    }
    if (path === "/api/plugins/preview-git" && method === "POST") {
      if (input.url === "https://github.com/acme/clean-git-kit") {
        return Response.json({
          preview: {
            name: "clean-git-kit",
            version: "0.9.1",
            description: "Clean plugin without MCP",
            source_url: input.url,
            source_ref: input.ref ?? "main",
            source_commit_sha: "999888777666555",
            skill_count: 1,
            hook_count: 0,
            mcp_count: 0,
            requires_mcp_trust: false,
            mcp_servers: [],
            files: [{ rel_path: ".claude-plugin/plugin.json", size_bytes: 120 }],
          },
        });
      }
      const isSyncPreview = plugins.some(item => item.id === "plg-git-mcp");
      return Response.json({
        preview: {
          name: "sec-ops-harness",
          version: isSyncPreview ? "2.2.0" : "2.1.0",
          description: "Security scanning plugin from GitHub",
          source_url: input.url,
          source_ref: input.ref ?? "main",
          source_commit_sha: isSyncPreview ? "fedcba9876543210" : "abcdef1234567890",
          skill_count: 2,
          hook_count: 1,
          hooks_json: { hooks: { PreComplete: [{ type: "command", name: "scan", command: "semgrep --config auto" }] } },
          mcp_count: 1,
          requires_mcp_trust: true,
          mcp_servers: [
            { name: "semgrep", transport: "stdio", command_or_url: "npx -y @semgrep/mcp" },
          ],
          files: [
            { rel_path: ".claude-plugin/plugin.json", size_bytes: 210 },
            { rel_path: "skills/audit/SKILL.md", size_bytes: 640 },
          ],
        },
      });
    }
    if (path === "/api/plugins/install-git" && method === "POST") {
      const installed = makePlugin({
        id: "plg-git-mcp",
        name: "sec-ops-harness",
        version: "2.1.0",
        description: "Security scanning plugin from GitHub",
        source_kind: "git",
        template_key: "",
        source_url: input.url,
        source_ref: input.ref ?? "main",
        source_commit_sha: "abcdef1234567890",
        auto_bind: Boolean(input.auto_bind),
        mcp_json: { mcpServers: { semgrep: { command: "npx" } } },
        file_count: 2,
      });
      plugins = [...plugins, installed];
      return Response.json({ plugin: installed }, { status: 201 });
    }
    if (path === "/api/plugins/plg-git-nomcp/sync-git" && method === "POST") {
      plugins = plugins.map(item => (item.id === "plg-git-nomcp" ? { ...item, source_commit_sha: "999888777666555" } : item));
      return Response.json({ plugin: plugins.find(item => item.id === "plg-git-nomcp") });
    }
    if (path === "/api/plugins/plg-git-mcp/sync-git" && method === "POST") {
      plugins = plugins.map(item => (item.id === "plg-git-mcp" ? { ...item, source_commit_sha: "fedcba9876543210" } : item));
      return Response.json({ plugin: plugins.find(item => item.id === "plg-git-mcp") });
    }
    return failure("not_found", 404);
  });

  const installedList = await screen.findByRole("list", { name: t("pluginsInstalledTitle") });
  expect(within(installedList).getByText("clean-git-kit")).toBeTruthy();
  expect(within(installedList).getByText(t("pluginSourceGit"))).toBeTruthy();
  expect(within(installedList).getByText("1112223")).toBeTruthy();

  // Sync for a Git plugin whose upstream remains MCP-free: previews first, then syncs with expected_commit_sha.
  const cleanRow = within(installedList).getByText("clean-git-kit").closest("li")!;
  fireEvent.click(within(cleanRow).getByRole("button", { name: t("pluginGitSync") }));
  await waitFor(() => expect(within(cleanRow).getByText("9998887")).toBeTruthy());

  // Open 2-step Git install dialog.
  click(t("pluginsGitInstallButton"));
  const dialog = within(await screen.findByRole("dialog", { name: t("pluginsGitDialogTitle") }));

  // Invalid non-HTTPS URL shows validation error.
  fireEvent.change(dialog.getByLabelText(t("pluginsGitUrlLabel")), { target: { value: "http://example.com/repo" } });
  fireEvent.click(dialog.getByRole("button", { name: t("pluginsGitPreviewAction") }));
  expect(dialog.getByText(t("pluginsGitUrlInvalid"))).toBeTruthy();

  // Valid HTTPS URL + optional branch ref triggers preview.
  fireEvent.change(dialog.getByLabelText(t("pluginsGitUrlLabel")), {
    target: { value: "https://github.com/acme/sec-ops-harness/tree/v2" },
  });
  fireEvent.change(dialog.getByLabelText(t("pluginsGitRefLabel")), { target: { value: "v2" } });
  fireEvent.click(dialog.getByRole("button", { name: t("pluginsGitPreviewAction") }));

  // Step 2 preview shows metadata, commit SHA, counts, files, and MCP warning gate.
  expect(await dialog.findByText("sec-ops-harness")).toBeTruthy();
  expect(dialog.getByText("v2.1.0")).toBeTruthy();
  expect(dialog.getByText("abcdef1")).toBeTruthy();
  expect(dialog.getByText(t("pluginTemplateCapabilities", { skills: 2, hooks: 1, mcp: 1, pages: 0 }))).toBeTruthy();
  expect(within(dialog.getByRole("list", { name: t("pluginHooksCommands") })).getByText("semgrep --config auto")).toBeTruthy();
  expect(dialog.getByText(".claude-plugin/plugin.json")).toBeTruthy();
  expect(dialog.getByText("skills/audit/SKILL.md")).toBeTruthy();
  expect(dialog.getByText(t("pluginsGitMcpWarningTitle"))).toBeTruthy();
  expect(dialog.getByText("semgrep")).toBeTruthy();
  expect(dialog.getByText("stdio")).toBeTruthy();
  expect(dialog.getByText("npx -y @semgrep/mcp")).toBeTruthy();

  // Submit button is gated until MCP trust checkbox is checked.
  const installBtn = dialog.getByRole<HTMLButtonElement>("button", { name: t("pluginsGitInstallSubmit") });
  expect(installBtn.disabled).toBe(true);

  fireEvent.click(dialog.getByLabelText(t("pluginsGitMcpTrustCheckbox")));
  expect(installBtn.disabled).toBe(false);

  fireEvent.click(dialog.getByLabelText(t("pluginAutoBindLabel")));
  fireEvent.click(installBtn);

  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(await within(installedList).findByText("sec-ops-harness")).toBeTruthy();

  // Syncing a Git plugin with incoming MCP servers previews first, displays incoming SHA + MCP list, and pins expected_commit_sha.
  const mcpRow = within(installedList).getByText("sec-ops-harness").closest("li")!;
  expect(within(mcpRow).getByText("abcdef1")).toBeTruthy();
  fireEvent.click(within(mcpRow).getByRole("button", { name: t("pluginGitSync") }));
  const confirm = within(await screen.findByRole("dialog", { name: t("pluginGitSyncConfirmTitle") }));
  expect(confirm.getByText("fedcba98")).toBeTruthy();
  expect(confirm.getByText("semgrep")).toBeTruthy();
  expect(confirm.getByText("npx -y @semgrep/mcp")).toBeTruthy();
  fireEvent.click(confirm.getByRole("button", { name: t("pluginGitSyncConfirmAction") }));
  await waitFor(() => expect(within(mcpRow).getByText("fedcba9")).toBeTruthy());

  expect(writes).toEqual([
    {
      path: "/api/plugins/preview-git",
      method: "POST",
      body: { plugin_id: "plg-git-nomcp", url: "https://github.com/acme/clean-git-kit", ref: "main" },
    },
    {
      path: "/api/plugins/plg-git-nomcp/sync-git",
      method: "POST",
      body: { expected_commit_sha: "999888777666555" },
    },
    {
      path: "/api/plugins/preview-git",
      method: "POST",
      body: { url: "https://github.com/acme/sec-ops-harness/tree/v2", ref: "v2" },
    },
    {
      path: "/api/plugins/install-git",
      method: "POST",
      body: {
        url: "https://github.com/acme/sec-ops-harness/tree/v2",
        ref: "v2",
        trust_mcp: true,
        expected_commit_sha: "abcdef1234567890",
        auto_bind: true,
        enabled: true,
      },
    },
    {
      path: "/api/plugins/preview-git",
      method: "POST",
      body: { plugin_id: "plg-git-mcp", url: "https://github.com/acme/sec-ops-harness/tree/v2", ref: "v2" },
    },
    {
      path: "/api/plugins/plg-git-mcp/sync-git",
      method: "POST",
      body: { trust_mcp: true, expected_commit_sha: "fedcba9876543210" },
    },
  ]);
});

test("PluginsSettingsPage requires MCP trust approval when syncing a previously MCP-free Git plugin whose upstream adds an MCP server", async () => {
  let plugins = [
    makePlugin({
      id: "plg-git-upgrade",
      name: "clean-to-mcp-kit",
      version: "1.0.0",
      source_kind: "git",
      template_key: "",
      source_url: "https://github.com/acme/clean-to-mcp-kit",
      source_ref: "main",
      source_commit_sha: "1000000011111111",
      mcp_json: {},
    }),
  ];

  const { writes } = mountSettings(<PluginsSettingsPage />, (path, method) => {
    if (path === "/api/plugins" && method === "GET") {
      return Response.json({ plugins });
    }
    if (path === "/api/plugins/catalog" && method === "GET") {
      return Response.json({ templates: [] });
    }
    if (path === "/api/plugins/preview-git" && method === "POST") {
      return Response.json({
        preview: {
          name: "clean-to-mcp-kit",
          version: "1.1.0",
          description: "Now bundles an external MCP server",
          source_url: "https://github.com/acme/clean-to-mcp-kit",
          source_ref: "main",
          source_commit_sha: "cafebabe12345678",
          skill_count: 1,
          hook_count: 0,
          mcp_count: 1,
          requires_mcp_trust: true,
          mcp_servers: [
            { name: "new-runner", transport: "stdio", command_or_url: "npx -y @acme/new-runner-mcp" },
          ],
          files: [{ rel_path: ".mcp.json", size_bytes: 96 }],
        },
      });
    }
    if (path === "/api/plugins/plg-git-upgrade/sync-git" && method === "POST") {
      plugins = plugins.map(item => (item.id === "plg-git-upgrade"
        ? {
            ...item,
            version: "1.1.0",
            source_commit_sha: "cafebabe12345678",
            mcp_json: { mcpServers: { "new-runner": { command: "npx" } } },
          }
        : item));
      return Response.json({ plugin: plugins[0] });
    }
    return failure("not_found", 404);
  });

  const installedList = await screen.findByRole("list", { name: t("pluginsInstalledTitle") });
  const row = within(installedList).getByText("clean-to-mcp-kit").closest("li")!;
  expect(within(row).getByText(t("pluginTemplateCapabilities", { skills: 1, hooks: 1, mcp: 0, pages: 0 }))).toBeTruthy();

  fireEvent.click(within(row).getByRole("button", { name: t("pluginGitSync") }));

  // Must NOT sync directly: opens confirmation dialog displaying incoming SHA (first 8 chars) and newly added MCP server.
  const confirm = within(await screen.findByRole("dialog", { name: t("pluginGitSyncConfirmTitle") }));
  expect(confirm.getByText("cafebabe")).toBeTruthy();
  expect(confirm.getByText("new-runner")).toBeTruthy();
  expect(confirm.getByText("stdio")).toBeTruthy();
  expect(confirm.getByText("npx -y @acme/new-runner-mcp")).toBeTruthy();
  expect(writes).toEqual([
    {
      path: "/api/plugins/preview-git",
      method: "POST",
      body: { plugin_id: "plg-git-upgrade", url: "https://github.com/acme/clean-to-mcp-kit", ref: "main" },
    },
  ]);

  fireEvent.click(confirm.getByRole("button", { name: t("pluginGitSyncConfirmAction") }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  await waitFor(() => expect(within(row).getByText("cafebab")).toBeTruthy());

  expect(writes).toEqual([
    {
      path: "/api/plugins/preview-git",
      method: "POST",
      body: { plugin_id: "plg-git-upgrade", url: "https://github.com/acme/clean-to-mcp-kit", ref: "main" },
    },
    {
      path: "/api/plugins/plg-git-upgrade/sync-git",
      method: "POST",
      body: { trust_mcp: true, expected_commit_sha: "cafebabe12345678" },
    },
  ]);
});

test("a Git sync with removed pages previews their data sources before applying the change", async () => {
  const previous = {
    id: "report", title: "Issue report", mount: "workspace",
    rows: [[{ type: "number", title: "Count", source: { kind: "issue_stats" } }]],
  };
  const plugin = makePlugin({
    name: "report-kit", source_kind: "git", source_url: "https://github.com/acme/report-kit",
    source_ref: "main", ui: { version: 1, pages: [previous] },
  });
  const { writes } = mountSettings(<PluginsSettingsPage />, (path, method) => {
    if (path === "/api/plugins" && method === "GET") return Response.json({ plugins: [plugin] });
    if (path === "/api/plugins/catalog") return Response.json({ templates: [] });
    if (path === "/api/plugins/preview-git") {
      return Response.json({ pages_changed: true, source_commit_sha: "12345678", ui: { version: 1, pages: [] } });
    }
    if (path === `/api/plugins/${plugin.id}/sync-git`) return Response.json({ plugin });
    return failure("not_found", 404);
  });
  fireEvent.click(await screen.findByRole("button", { name: t("pluginGitSync") }));
  const confirm = within(await screen.findByRole("dialog", { name: t("pluginPageSyncTitle") }));
  expect(confirm.getByText("Issue report")).toBeTruthy();
  expect(confirm.getByText(t("pluginSourceStats"), { exact: false })).toBeTruthy();
  expect(writes).toHaveLength(1);
  fireEvent.click(confirm.getByRole("button", { name: t("pluginGitSyncConfirmAction") }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes.at(-1)?.body).toEqual({ confirm_pages: true, trust_mcp: false, expected_commit_sha: "12345678" });
});

const pagesManifest = (title: string) => JSON.stringify({ version: 1, pages: [{ id: "report", mount: "workspace", title, rows: [[{ type: "text", markdown: "Hi" }]] }] });

test("an administrator replaces the pages of an imported plugin after previewing them", async () => {
  const plugin = makePlugin({ id: "plg-manual", name: "report-kit", source_kind: "manual", template_key: "",
    ui: { version: 1, pages: [{ id: "old", mount: "workspace", title: "Old page", rows: [[{ type: "text", markdown: "Old" }]] }] } });
  const { writes } = mountSettings(<PluginsSettingsPage />, (path, method) => {
    if (path === "/api/plugins" && method === "GET") return Response.json({ plugins: [plugin] });
    if (path === "/api/plugins/catalog") return Response.json({ templates: [] });
    if (path === "/api/plugins/preview-ui") {
      return Response.json({ ui: JSON.parse(pagesManifest("New page")), pages_changed: true,
        warnings: [{ field: "baton-ui.json.pages[0].rows[0][1]", code: "unsupported_block", value: "gauge" }] });
    }
    if (path === "/api/plugins/plg-manual/ui") return Response.json(plugin);
    if (path === "/api/plugins/plg-manual") {
      return Response.json({ ...plugin, files: [{ rel_path: "baton-ui.json", content: pagesManifest("Old page"), size_bytes: 10 }] });
    }
    return failure("not_found", 404);
  });
  expect(await screen.findByText(t("pluginTemplateCapabilities", { skills: 1, hooks: 1, mcp: 0, pages: 1 }))).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: t("pluginPagesEditNamed", { name: "report-kit" }) }));
  const dialog = within(await screen.findByRole("dialog"));
  await waitFor(() => expect((dialog.getByLabelText(t("pluginPagesManifestLabel")) as HTMLTextAreaElement).value).toBe(pagesManifest("Old page")));
  const file = new File([pagesManifest("New page")], "baton-ui.json", { type: "application/json" });
  fireEvent.change(dialog.getByLabelText(t("pluginPagesFileLabel")), { target: { files: [file] } });
  expect(await dialog.findByText(t("pluginPagesLoadedFile", { name: "baton-ui.json" }))).toBeTruthy();
  await waitFor(() => expect((dialog.getByLabelText(t("pluginPagesManifestLabel")) as HTMLTextAreaElement).value).toContain("New page"));
  fireEvent.click(dialog.getByRole("button", { name: t("pluginPagesPreviewAction") }));
  expect(await dialog.findByText("Old page")).toBeTruthy();
  expect(dialog.getByText("New page")).toBeTruthy();
  const result = dialog.getByRole("group", { name: t("pluginPagesPreviewResult") });
  await waitFor(() => expect(document.activeElement).toBe(result));
  expect(within(result).getByRole("heading", { name: t("pluginPagesRemovedByReplace") })).toBeTruthy();
  expect(dialog.getByText(t("pluginWarningUnsupportedBlock", { field: "baton-ui.json.pages[0].rows[0][1]", value: "gauge" }))).toBeTruthy();
  expect(writes.at(-1)).toMatchObject({ path: "/api/plugins/preview-ui", body: { plugin_id: "plg-manual", content: pagesManifest("New page") } });
  fireEvent.click(dialog.getByRole("button", { name: t("pluginPagesReplaceAction") }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes.at(-1)).toMatchObject({ path: "/api/plugins/plg-manual/ui", method: "PUT", body: { content: pagesManifest("New page"), confirm_pages: true } });
});

test("imported pages are previewed with the server's reason for an invalid description", async () => {
  let previews = 0;
  const { writes } = mountSettings(<PluginsSettingsPage />, (path, method) => {
    if (path === "/api/plugins" && method === "GET") return Response.json({ plugins: [] });
    if (path === "/api/plugins/catalog") return Response.json({ templates: [] });
    if (path === "/api/plugins/preview-ui") {
      previews += 1;
      return previews === 1
        ? Response.json({ error: { code: "validation", field: "baton-ui.json", message: "invalid JSON at line 1, column 2",
          details: { reason: "invalid_json", line: 1, column: 2 } } }, { status: 400 })
        : previews === 2
          ? Response.json({ error: { code: "validation", field: "baton-ui.json.pages[0].rows[0][0]", message: "a reason from a newer server",
            details: { reason: "from_the_future" } } }, { status: 400 })
          : Response.json({ ui: JSON.parse(pagesManifest("Pasted page")), pages_changed: true,
            warnings: [{ field: "baton-ui.json.pages[0].rows[0][0]", code: "unsupported_block", value: "gauge" }] });
    }
    if (path === "/api/plugins" && method === "POST") return Response.json(makePlugin({ name: "pasted" }), { status: 201 });
    return failure("not_found", 404);
  });
  fireEvent.click(await screen.findByRole("button", { name: t("pluginsImportButton") }));
  const dialog = within(await screen.findByRole("dialog"));
  fireEvent.change(dialog.getByLabelText(t("pluginsImportManifestLabel")), { target: { value: '{"name":"pasted"}' } });
  expect(dialog.queryByText(t("pluginPagesManifestHint"))).toBeNull();
  fireEvent.change(dialog.getByLabelText(t("pluginImportPagesLabel")), { target: { value: "{x" } });
  fireEvent.click(dialog.getByRole("button", { name: t("pluginPagesPreviewAction") }));
  const alert = await dialog.findByRole("alert");
  expect(alert.textContent).toBe(t("pluginManifestFieldError", { field: "baton-ui.json", reason: t("pluginReasonInvalidJson", { line: 1, column: 2 }) }));
  const result = dialog.getByRole("group", { name: t("pluginPagesPreviewResult") });
  expect(result.contains(alert)).toBe(true);
  // The result sits next to the actions, after every input, and takes focus so it is scrolled into view.
  expect(dialog.getByRole("checkbox").compareDocumentPosition(result) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  await waitFor(() => expect(document.activeElement).toBe(result));
  fireEvent.click(dialog.getByRole("button", { name: t("pluginPagesPreviewAction") }));
  await waitFor(() => expect(dialog.getByRole("alert").textContent).toBe(t("pluginManifestFieldError", {
    field: "baton-ui.json.pages[0].rows[0][0]", reason: "a reason from a newer server" })));
  fireEvent.change(dialog.getByLabelText(t("pluginImportPagesLabel")), { target: { value: pagesManifest("Pasted page") } });
  fireEvent.click(dialog.getByRole("button", { name: t("pluginPagesPreviewAction") }));
  expect(await dialog.findByText("Pasted page")).toBeTruthy();
  await waitFor(() => expect(document.activeElement).toBe(dialog.getByRole("group", { name: t("pluginPagesPreviewResult") })));
  expect(within(dialog.getByRole("group", { name: t("pluginPagesPreviewResult") })).getByText(
    t("pluginWarningUnsupportedBlock", { field: "baton-ui.json.pages[0].rows[0][0]", value: "gauge" }))).toBeTruthy();
  fireEvent.click(dialog.getByRole("button", { name: t("pluginImportConfirmPages") }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes.at(-1)).toMatchObject({ path: "/api/plugins", method: "POST", body: { name: "pasted", confirm_pages: true,
    files: [{ rel_path: ".claude-plugin/plugin.json", content: '{"name":"pasted"}' }, { rel_path: "baton-ui.json", content: pagesManifest("Pasted page") }] } });
});

test("templates show their localized text and installing one with pages confirms them", async () => {
  await activateLanguage("en");
  try {
    const template = { key: "issue-insights", name: "issue-insights", version: "1.0.0", description: "中文说明",
      localized: { "zh-CN": { name: "任务洞察", description: "中文说明" }, en: { name: "Issue insights", description: "Statistics" } },
      ui: JSON.parse(pagesManifest("Overview")) };
    const { writes } = mountSettings(<PluginsSettingsPage />, (path, method) => {
      if (path === "/api/plugins" && method === "GET") return Response.json({ plugins: [] });
      if (path === "/api/plugins/catalog") return Response.json({ templates: [template] });
      if (path === "/api/plugins/install-template") return Response.json(makePlugin({ name: "issue-insights" }), { status: 201 });
      return failure("not_found", 404);
    });
    expect(await screen.findByText("Issue insights")).toBeTruthy();
    expect(screen.getByText("Statistics")).toBeTruthy();
    expect(screen.getByText(t("pluginTemplateCapabilities", { skills: 0, hooks: 0, mcp: 0, pages: 1 }))).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: t("pluginInstallOneClick") }));
    await waitFor(() => expect(writes.at(-1)?.body).toEqual({ template_key: "issue-insights", confirm_pages: true }));
  } finally {
    await activateLanguage("zh-CN");
  }
});

test("the uninstall confirmation says pages and stored data are deleted", async () => {
  mountSettings(<PluginsSettingsPage />, (path, method) => {
    if (path === "/api/plugins" && method === "GET") return Response.json({ plugins: [makePlugin()] });
    if (path === "/api/plugins/catalog") return Response.json({ templates: [] });
    return failure("not_found", 404);
  });
  fireEvent.click(await screen.findByRole("button", { name: t("pluginUninstallNamed", { name: "code-review-harness" }) }));
  const dialog = await screen.findByRole("dialog");
  expect(within(dialog).getByRole("button", { name: t("pluginUninstall") })).toBeTruthy();
  const text = dialog.textContent ?? "";
  expect(text).toContain("页面");
  expect(text).toContain("数据");
});

test("an invalid plugin manifest moves focus to its field", async () => {
  mountSettings(<PluginsSettingsPage />, (path, method) => {
    if (path === "/api/plugins" && method === "GET") return Response.json({ plugins: [] });
    if (path === "/api/plugins/catalog") return Response.json({ templates: [] });
    return failure("not_found", 404);
  });
  fireEvent.click(await screen.findByRole("button", { name: t("pluginsImportButton") }));
  const dialog = within(await screen.findByRole("dialog"));
  const pages = dialog.getByLabelText(t("pluginImportPagesLabel"));
  pages.focus();
  fireEvent.click(dialog.getByRole("button", { name: t("pluginsImportSubmit") }));
  await waitFor(() => expect(document.activeElement).toBe(dialog.getByLabelText(t("pluginsImportManifestLabel"))));
});

test("row actions and dialogs name a template plugin by its displayed name", async () => {
  const template = { key: "issue-insights", name: "issue-insights", version: "1.0.0", description: "Statistics",
    localized: { "zh-CN": { name: "任务洞察", description: "统计" }, en: { name: "Issue insights", description: "Statistics" } } };
  mountSettings(<PluginsSettingsPage />, (path, method) => {
    if (path === "/api/plugins" && method === "GET") {
      return Response.json({ plugins: [makePlugin({ name: "issue-insights", template_key: "issue-insights", description: "Statistics" })] });
    }
    if (path === "/api/plugins/catalog") return Response.json({ templates: [template] });
    return failure("not_found", 404);
  });
  expect(await screen.findByRole("switch", { name: t("pluginToggleEnabledNamed", { name: "任务洞察" }) })).toBeTruthy();
  expect(screen.getByRole("switch", { name: t("pluginToggleAutoBindNamed", { name: "任务洞察" }) })).toBeTruthy();
  expect(screen.getByRole("button", { name: t("pluginPagesEditNamed", { name: "任务洞察" }) })).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: t("pluginUninstallNamed", { name: "任务洞察" }) }));
  expect((await screen.findByRole("dialog")).textContent).toContain("任务洞察");
});
