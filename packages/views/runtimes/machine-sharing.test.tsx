import { fireEvent, screen, within } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { t } from "../i18n";
import { DesktopBridgeProvider, type DesktopBridge, type DesktopState } from "../platform/desktop-bridge";
import { failure, mountSettings } from "../settings/settings-test-support";
import { workspace } from "../test-support";
import { RuntimesPage } from "./runtimes-page";

const timestamp = "2026-12-01T10:00:00Z";
const runtime = {
  id: "runtime-1", workspace_id: workspace.id, owner_user_id: "alice", machine_id: "machine-1",
  machine_name: "Build station", reported_machine_name: "build-01.local", cli_kind: "claude", cli_version: "2.1.0",
  max_concurrency: 4, boot_id: "boot-1", generation: 1, last_heartbeat_at: timestamp, created_at: timestamp,
  updated_at: timestamp, online: true, sharing_mode: "workspace", shared_user_ids: [],
};
const members = [
  { user_id: "alice", name: "Alice Chen", email: "alice@example.test", role: "member" },
  { user_id: "bob", name: "Bob Li", email: "bob@example.test", role: "member" },
  { user_id: "carol", name: "Carol Wu", email: "carol@example.test", role: "member" },
];

function mountMachines(machines: object[], role: "owner" | "admin" | "member", write?: (path: string, method: string, body: unknown) => Response) {
  return mountSettings(<RuntimesPage />, (path, method, body) => {
    if (path === "/api/members") return Response.json({ members });
    if (path === "/api/agents") return Response.json({ agents: [] });
    if (method !== "GET" && write) return write(path, method, body);
    return Response.json({ runtimes: machines });
  }, role);
}

const actions = (name: string) => ({ name: t("runtimeMachineActionsNamed", { name }) });

async function openMachineMenu(machine: string, item: string) {
  const row = within(await screen.findByRole("row", { name: new RegExp(machine, "u") }));
  fireEvent.click(row.getByRole("button", actions(machine)));
  fireEvent.click(await screen.findByRole("menuitem", { name: item }));
}

test("each machine shows its sharing; only the people who manage it see the member count and the machine menu", async () => {
  mountMachines([
    { ...runtime, sharing_mode: "members", shared_user_ids: ["bob", "carol"] },
    { ...runtime, id: "runtime-2", machine_id: "machine-2", machine_name: "Studio", owner_user_id: "bob", sharing_mode: "members" },
    { ...runtime, id: "runtime-3", machine_id: "machine-3", machine_name: "Kiosk", owner_user_id: "bob", sharing_mode: "private" },
    { ...runtime, id: "runtime-4", machine_id: "machine-4", machine_name: "Rack", owner_user_id: "bob" },
    { ...runtime, id: "runtime-5", machine_id: "machine-5", machine_name: "Future", owner_user_id: "bob", sharing_mode: "team" },
  ], "member");

  const own = within(await screen.findByRole("row", { name: /Build station/u }));
  expect(own.getByText(t("runtimeSharingMembersCount", { count: 2 }))).toBeTruthy();
  expect(own.getByRole("button", actions("Build station"))).toBeTruthy();
  const shared = within(screen.getByRole("row", { name: /Studio/u }));
  expect(shared.getByText(t("runtimeSharingMembers"))).toBeTruthy();
  expect(shared.queryByRole("button", actions("Studio"))).toBeNull();
  expect(within(screen.getByRole("row", { name: /Kiosk/u })).getByText(t("runtimeSharingPrivate"))).toBeTruthy();
  expect(within(screen.getByRole("row", { name: /Rack/u })).getByText(t("runtimeSharingWorkspace"))).toBeTruthy();
  const future = within(screen.getByRole("row", { name: /Future/u }));
  for (const key of ["runtimeSharingWorkspace", "runtimeSharingMembers", "runtimeSharingPrivate"] as const) {
    expect(future.queryByText(t(key))).toBeNull();
  }
});

test("renaming a machine prefills its name, sends the trimmed name and shows a rejected name inline", async () => {
  let rejectNext = true;
  const { writes } = mountMachines([runtime], "member", (path, method, body) => {
    if (rejectNext) {
      rejectNext = false;
      return Response.json({ error: { code: "validation", message: "machine_name must be 1 to 80 characters", field: "machine_name" } }, { status: 400 });
    }
    return Response.json({ runtimes: [{ ...runtime, machine_name: (body as { machine_name: string }).machine_name }] });
  });
  await openMachineMenu("Build station", t("runtimeRenameMachine"));
  const dialog = within(screen.getByRole("dialog", { name: t("runtimeRenameMachine") }));
  const input = dialog.getByLabelText(t("runtimeMachineNameLabel"));
  expect((input as HTMLInputElement).value).toBe("Build station");
  expect(input.getAttribute("placeholder")).toBe("build-01.local");

  fireEvent.change(input, { target: { value: "   " } });
  fireEvent.click(dialog.getByRole("button", { name: t("save") }));
  expect(await dialog.findByText(t("runtimeMachineNameRequired"))).toBeTruthy();
  expect(writes).toEqual([]);

  fireEvent.change(input, { target: { value: "  Team box " } });
  fireEvent.click(dialog.getByRole("button", { name: t("save") }));
  expect(await dialog.findByText(t("errorValidation"))).toBeTruthy();
  fireEvent.click(dialog.getByRole("button", { name: t("save") }));
  await vi.waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes.at(-1)).toEqual({ path: "/api/runtimes/runtime-1", method: "PATCH", body: { machine_name: "Team box" } });
});

test("sharing settings pick specific members from a searchable list that leaves out the machine's owner", async () => {
  let failNext = true;
  const { writes } = mountMachines([{ ...runtime, sharing_mode: "members", shared_user_ids: ["bob"] }], "admin", () => {
    if (failNext) {
      failNext = false;
      return failure("forbidden", 403);
    }
    return Response.json({ runtimes: [{ ...runtime, sharing_mode: "members", shared_user_ids: ["bob", "carol"] }] });
  });
  await openMachineMenu("Build station", t("runtimeSharingSettings"));
  const dialog = within(screen.getByRole("dialog", { name: t("runtimeSharingTitle", { name: "Build station" }) }));
  const modes = within(dialog.getByRole("radiogroup", { name: t("runtimeSharingModeLabel") }));
  expect(modes.getByRole("radio", { name: t("runtimeSharingMembers") }).getAttribute("aria-checked")).toBe("true");

  expect(await dialog.findByRole("checkbox", { name: /Bob Li/u })).toHaveProperty("checked", true);
  expect(dialog.queryByRole("checkbox", { name: /Alice Chen/u })).toBeNull();
  fireEvent.change(dialog.getByRole("searchbox", { name: t("runtimeSharingSearch") }), { target: { value: "CAROL" } });
  expect(dialog.queryByRole("checkbox", { name: /Bob Li/u })).toBeNull();
  fireEvent.click(dialog.getByRole("checkbox", { name: /Carol Wu/u }));
  fireEvent.change(dialog.getByRole("searchbox", { name: t("runtimeSharingSearch") }), { target: { value: "nobody" } });
  expect(dialog.getByText(t("runtimeSharingNoMembers"))).toBeTruthy();

  fireEvent.click(dialog.getByRole("button", { name: t("save") }));
  expect((await dialog.findByRole("alert")).textContent).toBe(t("errorForbidden"));
  fireEvent.click(dialog.getByRole("button", { name: t("save") }));
  await vi.waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes.at(-1)).toEqual({
    path: "/api/runtimes/runtime-1/sharing", method: "PUT", body: { sharing_mode: "members", shared_user_ids: ["bob", "carol"] },
  });
});

test("switching a machine to owner only drops the member list, and an unknown mode starts there", async () => {
  const { writes } = mountMachines([{ ...runtime, sharing_mode: "team", shared_user_ids: ["bob"] }], "member",
    () => Response.json({ runtimes: [{ ...runtime, sharing_mode: "private" }] }));
  await openMachineMenu("Build station", t("runtimeSharingSettings"));
  const dialog = within(screen.getByRole("dialog", { name: t("runtimeSharingTitle", { name: "Build station" }) }));
  expect(dialog.getByRole("radio", { name: t("runtimeSharingPrivate") }).getAttribute("aria-checked")).toBe("true");
  expect(dialog.queryByRole("checkbox")).toBeNull();
  fireEvent.click(dialog.getByRole("radio", { name: t("runtimeSharingMembers") }));
  expect(await dialog.findByRole("checkbox", { name: /Bob Li/u })).toHaveProperty("checked", true);
  fireEvent.click(dialog.getByRole("radio", { name: t("runtimeSharingPrivate") }));
  fireEvent.click(dialog.getByRole("button", { name: t("save") }));
  await vi.waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes).toEqual([{ path: "/api/runtimes/runtime-1/sharing", method: "PUT", body: { sharing_mode: "private", shared_user_ids: [] } }]);
});

test("a renamed machine still carries the this-machine badge on the desktop that runs it", async () => {
  const state = {
    platform: "darwin", arch: "arm64", serverUrl: "https://baton.test", autoUpdateApp: true, launchAtLogin: false,
    notificationsEnabled: true,
    update: { status: "idle", currentVersion: "0.5.0", latestVersion: null, downloadPercent: null, checkedAt: null, error: null },
    daemon: {
      enabled: true, status: "running", pid: 1, machineName: "build-01.local", browseRoot: "/", maxConcurrency: 2,
      workspaceId: workspace.id, binaryPath: null, error: null, logs: [],
    },
  } satisfies DesktopState;
  const bridge: DesktopBridge = {
    getState: vi.fn().mockResolvedValue(state), subscribe: vi.fn().mockReturnValue(() => {}), updateConfig: vi.fn(),
    pickDirectory: vi.fn(), openPath: vi.fn(), restartDaemon: vi.fn(), checkForUpdates: vi.fn(), downloadUpdate: vi.fn(),
    quitAndInstallUpdate: vi.fn(), notify: vi.fn(),
  };
  mountSettings(<DesktopBridgeProvider bridge={bridge}><RuntimesPage /></DesktopBridgeProvider>, path =>
    path === "/api/members" ? Response.json({ members }) : Response.json({ runtimes: [runtime] }), "member");
  const row = within(await screen.findByRole("row", { name: /Build station/u }));
  expect(await row.findByText(t("runtimeThisMachine"))).toBeTruthy();
});
