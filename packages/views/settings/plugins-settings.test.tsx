import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { t } from "../i18n";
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
  expect(within(installedList).getByText(t("pluginCapabilitySummary", { files: 2, hooks: 1, mcp: 0 }))).toBeTruthy();

  // Official template catalog shows already installed template disabled and allows 1-click install of another.
  const catalogList = screen.getByRole("list", { name: t("pluginsCatalogTitle") });
  expect(within(catalogList).getAllByRole("listitem")).toHaveLength(4);
  const reviewCard = within(catalogList).getByText("code-review-harness").closest("li")!;
  expect(within(reviewCard).getByRole("button", { name: t("pluginInstalledBadge") })).toHaveProperty("disabled", true);

  const tddCard = within(catalogList).getByText("tdd-verification-gate").closest("li")!;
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
  fireEvent.click(confirm.getByRole("button", { name: t("pluginConfirmUninstall") }));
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
  expect(screen.queryByRole("button", { name: t("pluginInstallOneClick") })).toBeNull();
  expect(screen.queryByRole("button", { name: t("pluginUninstallNamed", { name: "code-review-harness" }) })).toBeNull();
  for (const sw of screen.getAllByRole<HTMLInputElement>("switch")) {
    expect(sw.disabled).toBe(true);
  }
});
