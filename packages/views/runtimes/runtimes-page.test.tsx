import { KNOWN_CLI_KINDS } from "@baton/core";
import { fireEvent, screen, within } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { t } from "../i18n";
import { failure, mountSettings } from "../settings/settings-test-support";
import { workspace } from "../test-support";
import { RuntimesPage } from "./runtimes-page";

const timestamp = "2026-12-01T10:00:00Z";

const baseRuntime = {
  id: "runtime-1",
  workspace_id: workspace.id,
  owner_user_id: "alice",
  machine_id: "machine-1",
  machine_name: "Build station",
  cli_kind: "prof_claude-bedrock",
  cli_version: "1.0.0",
  max_concurrency: 8,
  boot_id: "boot-1",
  generation: 1,
  last_heartbeat_at: timestamp,
  created_at: timestamp,
  updated_at: timestamp,
  online: true,
};

const baseProfile = {
  id: "profile-1",
  workspace_id: workspace.id,
  created_by: "alice",
  machine_id: "machine-1",
  name: "Claude Bedrock Gateway",
  slug: "claude-bedrock",
  runtime_key: "prof_claude-bedrock",
  protocol_family: "claude",
  command_path: "/usr/local/bin/claude-bedrock-wrapper",
  fixed_args: ["--region", "us-east-1"],
  env_keys: ["ANTHROPIC_BASE_URL", "AWS_REGION"],
  description: "Internal gateway wrapper",
  enabled: true,
  created_at: timestamp,
  updated_at: timestamp,
};

test("admins manage custom runtime profiles (create, edit, toggle, delete with 409 runtime_in_use) and resolve prof_* badges", async () => {
  let profiles = [baseProfile];
  let failDeleteInUse = true;

  const { writes } = mountSettings(
    <RuntimesPage />,
    (path, method, body) => {
      if (path === "/api/agents") return Response.json({ agents: [] });
      if (path === "/api/agents/workload") return Response.json({ agents: [] });
      if (path === "/api/members") {
        return Response.json({
          members: [{ user_id: "alice", name: "Alice", email: "alice@example.test", role: "owner" }],
        });
      }
      if (path === "/api/runtime-profiles" && method === "GET") {
        return Response.json({ profiles });
      }
      if (path === "/api/runtime-profiles" && method === "POST") {
        const payload = body as Record<string, unknown>;
        const created = {
          ...baseProfile,
          id: "profile-2",
          name: String(payload.name),
          slug: String(payload.slug),
          runtime_key: `prof_${String(payload.slug)}`,
          protocol_family: String(payload.protocol_family),
          command_path: String(payload.command_path),
          fixed_args: payload.fixed_args as string[],
          env_keys: Object.keys((payload.env_overrides ?? {}) as Record<string, string>),
          machine_id: String(payload.machine_id),
          description: String(payload.description ?? ""),
          enabled: Boolean(payload.enabled),
        };
        profiles = [...profiles, created];
        return Response.json({ profile: created }, { status: 201 });
      }
      if (path.startsWith("/api/runtime-profiles/") && method === "PATCH") {
        const id = path.slice("/api/runtime-profiles/".length);
        const patch = body as Record<string, unknown>;
        const existing = profiles.find(item => item.id === id) ?? baseProfile;
        const updated = {
          ...existing,
          ...(patch.name !== undefined ? { name: String(patch.name) } : {}),
          ...(patch.command_path !== undefined ? { command_path: String(patch.command_path) } : {}),
          ...(patch.fixed_args !== undefined ? { fixed_args: patch.fixed_args as string[] } : {}),
          ...(patch.env_overrides !== undefined
            ? { env_keys: Object.keys(patch.env_overrides as Record<string, string>) }
            : {}),
          ...(patch.machine_id !== undefined ? { machine_id: String(patch.machine_id) } : {}),
          ...(patch.description !== undefined ? { description: String(patch.description) } : {}),
          ...(patch.enabled !== undefined ? { enabled: Boolean(patch.enabled) } : {}),
        };
        profiles = profiles.map(item => (item.id === id ? updated : item));
        return Response.json({ profile: updated });
      }
      if (path.startsWith("/api/runtime-profiles/") && method === "DELETE") {
        if (failDeleteInUse) return failure("runtime_in_use", 409);
        const id = path.slice("/api/runtime-profiles/".length);
        profiles = profiles.filter(item => item.id !== id);
        return Response.json({ deleted: true });
      }
      return Response.json({ runtimes: [baseRuntime] });
    },
    "admin",
  );

  // Machine table resolves prof_claude-bedrock display name from RuntimeProfile[]
  const machineRow = within(await screen.findByRole("row", { name: /Build station/u }));
  expect(await machineRow.findByText("Claude Bedrock Gateway")).toBeTruthy();

  // Profiles panel displays configured profile metadata and masked env keys
  const panel = within(await screen.findByRole("region", { name: t("runtimeProfilesTitle") }));
  expect(panel.getByText("prof_claude-bedrock")).toBeTruthy();
  expect(panel.getByText("Claude Code")).toBeTruthy();
  expect(panel.getByText("/usr/local/bin/claude-bedrock-wrapper")).toBeTruthy();
  expect(panel.getByText(t("runtimeProfileArgsCount", { count: 2 }))).toBeTruthy();
  expect(panel.getByText(t("runtimeProfileEnvMasked", { key: "ANTHROPIC_BASE_URL" }))).toBeTruthy();
  expect(panel.getByText(t("runtimeProfileEnvMasked", { key: "AWS_REGION" }))).toBeTruthy();

  // Create a new profile via dialog (verifying auto-derived slug & all 34 protocol family options)
  fireEvent.click(panel.getByRole("button", { name: t("runtimeProfileCreate") }));
  const createDialog = within(screen.getByRole("dialog", { name: t("runtimeProfileCreateTitle") }));

  const protocolSelect = createDialog.getByLabelText(t("runtimeProfileProtocolLabel")) as HTMLSelectElement;
  expect(protocolSelect.querySelectorAll("option")).toHaveLength(KNOWN_CLI_KINDS.length);

  fireEvent.change(createDialog.getByLabelText(t("runtimeProfileNameLabel")), {
    target: { value: "Kimi Proxy Wrapper" },
  });
  const slugInput = createDialog.getByLabelText(t("runtimeProfileSlugLabel")) as HTMLInputElement;
  expect(slugInput.value).toBe("kimi-proxy-wrapper");
  expect(createDialog.getByText(t("runtimeProfileSlugHint", { runtimeKey: "prof_kimi-proxy-wrapper" }))).toBeTruthy();

  fireEvent.change(protocolSelect, { target: { value: "kimi" } });
  fireEvent.change(createDialog.getByLabelText(t("runtimeProfileMachineSelectLabel")), {
    target: { value: "__custom__" },
  });
  fireEvent.change(createDialog.getByLabelText(t("runtimeProfileMachineCustomLabel")), {
    target: { value: "machine-gpu-2" },
  });
  fireEvent.change(createDialog.getByLabelText(t("runtimeProfileCommandLabel")), {
    target: { value: "/opt/wrappers/kimi-proxy" },
  });
  fireEvent.change(createDialog.getByLabelText(t("runtimeProfileFixedArgsLabel")), {
    target: { value: "--mode\nagent" },
  });
  fireEvent.change(createDialog.getByLabelText(t("runtimeProfileEnvLabel")), {
    target: { value: "KIMI_API_KEY=sk-secret-123\nKIMI_TIMEOUT=30" },
  });
  fireEvent.click(createDialog.getByRole("button", { name: t("runtimeProfileSaveCreate") }));

  await vi.waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes.at(-1)).toEqual({
    path: "/api/runtime-profiles",
    method: "POST",
    body: {
      name: "Kimi Proxy Wrapper",
      slug: "kimi-proxy-wrapper",
      protocol_family: "kimi",
      command_path: "/opt/wrappers/kimi-proxy",
      fixed_args: ["--mode", "agent"],
      env_overrides: { KIMI_API_KEY: "sk-secret-123", KIMI_TIMEOUT: "30" },
      machine_id: "machine-gpu-2",
      description: "",
      enabled: true,
    },
  });
  expect(await panel.findByText("Kimi Proxy Wrapper")).toBeTruthy();
  expect(panel.getByText("Kimi Code")).toBeTruthy();

  // Edit existing profile without touching env overrides -> omits env_overrides so write-only secrets stay intact
  fireEvent.click(panel.getByRole("button", { name: t("runtimeProfileEditNamed", { name: "Claude Bedrock Gateway" }) }));
  const editDialog = within(screen.getByRole("dialog", { name: t("runtimeProfileEditTitle") }));
  expect((editDialog.getByLabelText(t("runtimeProfileSlugLabel")) as HTMLInputElement).readOnly).toBe(true);
  expect(
    editDialog.getByText(t("runtimeProfileEnvExistingHint", { keys: "ANTHROPIC_BASE_URL, AWS_REGION" })),
  ).toBeTruthy();
  fireEvent.change(editDialog.getByLabelText(t("runtimeProfileCommandLabel")), {
    target: { value: "/usr/local/bin/claude-v2-wrapper" },
  });
  fireEvent.click(editDialog.getByRole("button", { name: t("save") }));
  await vi.waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes.at(-1)).toEqual({
    path: "/api/runtime-profiles/profile-1",
    method: "PATCH",
    body: {
      name: "Claude Bedrock Gateway",
      command_path: "/usr/local/bin/claude-v2-wrapper",
      fixed_args: ["--region", "us-east-1"],
      machine_id: "machine-1",
      description: "Internal gateway wrapper",
      enabled: true,
    },
  });

  // Delete conflict 409 runtime_in_use keeps dialog open with clean message, then succeeds when cleared
  fireEvent.click(panel.getByRole("button", { name: t("runtimeProfileDeleteNamed", { name: "Kimi Proxy Wrapper" }) }));
  const confirmDialog = within(screen.getByRole("dialog", { name: t("runtimeProfileConfirmDelete") }));
  fireEvent.click(confirmDialog.getByRole("button", { name: t("runtimeProfileConfirmDelete") }));
  expect((await confirmDialog.findByRole("alert")).textContent).toBe(t("errorRuntimeInUse"));

  failDeleteInUse = false;
  fireEvent.click(confirmDialog.getByRole("button", { name: t("runtimeProfileConfirmDelete") }));
  await vi.waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  await vi.waitFor(() => expect(panel.queryByText("Kimi Proxy Wrapper")).toBeNull());
});

test("regular members get a read-only view of configured runtime profiles without create, edit, or delete buttons", async () => {
  mountSettings(
    <RuntimesPage />,
    path => {
      if (path === "/api/agents") return Response.json({ agents: [] });
      if (path === "/api/agents/workload") return Response.json({ agents: [] });
      if (path === "/api/runtime-profiles") return Response.json({ profiles: [baseProfile] });
      return Response.json({ runtimes: [baseRuntime] });
    },
    "member",
  );

  const panel = within(await screen.findByRole("region", { name: t("runtimeProfilesTitle") }));
  expect(panel.getByText("Claude Bedrock Gateway")).toBeTruthy();
  expect(panel.getByText(t("runtimeProfilesReadOnly"))).toBeTruthy();
  expect(panel.queryByRole("button", { name: t("runtimeProfileCreate") })).toBeNull();
  expect(panel.queryByRole("button", { name: t("runtimeProfileEditNamed", { name: "Claude Bedrock Gateway" }) })).toBeNull();
  expect(panel.queryByRole("button", { name: t("runtimeProfileDeleteNamed", { name: "Claude Bedrock Gateway" }) })).toBeNull();
});
