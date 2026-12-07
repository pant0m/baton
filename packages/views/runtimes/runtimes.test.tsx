import { cliKindLabel, RuntimeSchema, workKeys } from "@baton/core";
import { act, fireEvent, screen, within } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { t } from "../i18n";
import { DesktopBridgeProvider, type DesktopBridge, type DesktopState } from "../platform/desktop-bridge";
import { failure, mountSettings } from "../settings/settings-test-support";
import { activeAgent, archivedAgent, workspace } from "../test-support";
import { connectCommands, desktopReleasesUrl, detectConnectOS, newOnlineRuntime, onlineRuntimeIds, resolveAppUrl, resolveServerUrl } from "./connect-commands";
import { cliKindTone } from "../shared/runtime-display";
import { CLILogo } from "../shared/cli-logo";
import { RuntimesPage } from "./runtimes-page";

const timestamp = "2026-11-27T00:00:00Z";
const runtime = {
  id: "runtime-1", workspace_id: workspace.id, owner_user_id: "alice",
  machine_id: "machine-1", machine_name: "Build station", cli_kind: "pi", cli_version: "1.6.1",
  max_concurrency: 20, boot_id: "boot", generation: 1, last_heartbeat_at: timestamp,
  created_at: timestamp, updated_at: timestamp, online: true,
};
const offline = { ...runtime, id: "runtime-2", machine_id: "machine-2", machine_name: "Laptop", online: false };

test("this machine on the default web address runs a single setup command", () => {
  expect(connectCommands({ target: "this", appUrl: "http://127.0.0.1:3000/", slug: "acme", serverUrl: "<api>" })).toEqual([
    { kind: "setup", command: "baton setup --workspace acme --all-workspaces" },
  ]);
});

test("this machine on localhost or IPv6 loopback port 3000 passes app-url without an unnecessary server-url", () => {
  for (const appUrl of ["http://localhost:3000/", "http://[::1]:3000/"]) {
    expect(connectCommands({ target: "this", appUrl, slug: "acme", serverUrl: "<api>" })).toEqual([
      { kind: "setup", command: `baton setup --app-url ${appUrl.slice(0, -1)} --workspace acme --all-workspaces` },
    ]);
  }
});

test("this machine on a custom web address passes app-url and quotes angle-bracket server-url placeholders", () => {
  expect(connectCommands({ target: "this", appUrl: "http://127.0.0.1:3001/", slug: "acme", serverUrl: "<api>" })).toEqual([
    { kind: "setup", command: "baton setup --app-url http://127.0.0.1:3001 --server-url '<api>' --workspace acme --all-workspaces" },
  ]);
});

test("another machine from a loopback web origin installs via serverUrl and runs token setup", () => {
  expect(connectCommands({ target: "other", appUrl: "http://127.0.0.1:3000/", slug: "acme", serverUrl: "<api>" })).toEqual([
    { kind: "install", command: "curl -fsSL '<api>/api/cli/install.sh' | sh" },
    { kind: "setupToken", command: "baton setup --server-url '<api>' --token --workspace acme --all-workspaces" },
  ]);
  expect(connectCommands({ target: "other", appUrl: "http://localhost:13100/", slug: "acme", serverUrl: "https://api.example.test/" })).toEqual([
    { kind: "install", command: "curl -fsSL https://api.example.test/api/cli/install.sh | sh" },
    { kind: "setupToken", command: "baton setup --server-url https://api.example.test --token --workspace acme --all-workspaces" },
  ]);
});

test("resolveServerUrl prefers apiBaseUrl, then desktopServerUrl, then non-loopback appUrl, then fallback", () => {
  expect(resolveServerUrl({ appUrl: "http://127.0.0.1:3000", apiBaseUrl: "https://api.example.test/", fallback: "<api>" }))
    .toBe("https://api.example.test");
  expect(resolveServerUrl({ appUrl: "http://127.0.0.1:55750", apiBaseUrl: "", desktopServerUrl: "https://114.55.231.136/", target: "other", fallback: "<api>" }))
    .toBe("https://114.55.231.136");
  expect(resolveServerUrl({ appUrl: "http://127.0.0.1:55750", apiBaseUrl: "", desktopServerUrl: "http://127.0.0.1:8080/", target: "this", fallback: "<api>" }))
    .toBe("http://127.0.0.1:8080");
  expect(resolveServerUrl({ appUrl: "http://127.0.0.1:55750", apiBaseUrl: "", desktopServerUrl: "http://127.0.0.1:8080/", target: "other", fallback: "<api>" }))
    .toBe("<api>");
  expect(resolveServerUrl({ appUrl: "https://114.55.231.136/", apiBaseUrl: "", fallback: "<api>" }))
    .toBe("https://114.55.231.136");
  expect(resolveServerUrl({ appUrl: "http://127.0.0.1:3000", apiBaseUrl: "", fallback: "<api>" }))
    .toBe("<api>");
  expect(resolveAppUrl({ windowOrigin: "http://127.0.0.1:55750", desktopServerUrl: "https://114.55.231.136/" }))
    .toBe("https://114.55.231.136");
  expect(resolveAppUrl({ windowOrigin: "http://127.0.0.1:55750", desktopServerUrl: "http://127.0.0.1:8080/" }))
    .toBe("http://127.0.0.1:55750");
});

test("this machine on a public non-loopback origin includes install step before setup", () => {
  expect(connectCommands({
    target: "this",
    appUrl: "https://114.55.231.136/",
    slug: "acme",
    serverUrl: "https://114.55.231.136",
  })).toEqual([
    { kind: "install", command: "curl -fsSL https://114.55.231.136/api/cli/install.sh | sh" },
    { kind: "setup", command: "baton setup --app-url https://114.55.231.136 --server-url https://114.55.231.136 --workspace acme --all-workspaces" },
  ]);
});

test("another machine from a public web origin installs directly from appUrl and runs token setup", () => {
  expect(connectCommands({ target: "other", appUrl: "https://baton.example.test/", slug: "acme", serverUrl: "<api>" })).toEqual([
    { kind: "install", command: "curl -fsSL https://baton.example.test/api/cli/install.sh | sh" },
    { kind: "setupToken", command: "baton setup --server-url '<api>' --token --workspace acme --all-workspaces" },
  ]);
});

test("detectConnectOS maps win32 to windows and darwin/linux to unix", () => {
  expect(detectConnectOS("win32")).toBe("windows");
  expect(detectConnectOS("darwin")).toBe("unix");
  expect(detectConnectOS("linux")).toBe("unix");
});

test("Windows PowerShell connect commands use irm/iex and quote placeholders safely", () => {
  expect(connectCommands({
    target: "other",
    appUrl: "https://baton.example.test/",
    slug: "acme",
    serverUrl: "https://baton.example.test",
    os: "windows",
  })).toEqual([
    { kind: "install", command: "irm https://baton.example.test/api/cli/install.ps1 | iex" },
    { kind: "setupToken", command: "baton setup --server-url https://baton.example.test --token --workspace acme --all-workspaces" },
  ]);
  expect(connectCommands({
    target: "other",
    appUrl: "http://127.0.0.1:3000/",
    slug: "acme",
    serverUrl: "<服务端网址>",
    os: "windows",
  })).toEqual([
    { kind: "install", command: "irm '<服务端网址>/api/cli/install.ps1' | iex" },
    { kind: "setupToken", command: "baton setup --server-url '<服务端网址>' --token --workspace acme --all-workspaces" },
  ]);
});

test("a runtime counts as newly connected only if it is online and was not online before", () => {
  const [first, second] = [RuntimeSchema.parse(runtime), RuntimeSchema.parse(offline)];
  const known = onlineRuntimeIds([first, second]);
  expect([...known]).toEqual(["runtime-1"]);
  expect(newOnlineRuntime([first, second], known)).toBeUndefined();
  expect(newOnlineRuntime([first, { ...second, online: true }], known)?.id).toBe("runtime-2");
});

test("members see online runtimes grouped by machine with metadata and expandable CLI details; offline ones are hidden until shown", async () => {
  mountSettings(<RuntimesPage />, path => {
    if (path === "/api/members") {
      return Response.json({ members: [{ user_id: "alice", name: "Alice Chen", email: "alice@example.test", role: "owner" }] });
    }
    if (path === "/api/agents") {
      return Response.json({ agents: [{ ...activeAgent, runtime_id: runtime.id }, archivedAgent] });
    }
    if (path === "/api/agents/workload") {
      return Response.json({ agents: [{ agent_id: activeAgent.id, online: true, queued: 0, running: 2 }] });
    }
    return Response.json({ runtimes: [runtime, { ...offline, last_heartbeat_at: "1970-01-01T00:00:00Z" }] });
  }, "member");
  const onlineRow = within(await screen.findByRole("row", { name: /Build station/u }));
  expect(onlineRow.getByText("pi 1.6.1")).toBeTruthy();
  expect(await onlineRow.findByText("Alice Chen")).toBeTruthy();
  expect(await onlineRow.findByText(t("runtimeLoadRunning", { count: 2 }))).toBeTruthy();
  expect(onlineRow.getByText(t("runtimeOnline"))).toBeTruthy();
  expect(onlineRow.getByRole("time").getAttribute("datetime")).toBe(timestamp);
  expect(screen.queryByRole("row", { name: /Laptop/u })).toBeNull();
  expect(screen.getByText(t("runtimeOfflineHidden", { count: 1 }))).toBeTruthy();

  // Expanding the machine row reveals machineId and per-CLI concurrency and heartbeat details.
  fireEvent.click(onlineRow.getByRole("button", { name: t("runtimeExpandMachine", { name: "Build station" }) }));
  const detailRegion = within(screen.getByRole("region", { name: t("runtimeMachineCliList", { name: "Build station" }) }));
  expect(detailRegion.getByText(runtime.machine_id)).toBeTruthy();
  expect(detailRegion.getByText(`${t("agentConcurrency")}: 20`)).toBeTruthy();

  fireEvent.click(screen.getByLabelText(t("runtimeShowOffline")));
  const offlineRow = within(screen.getByRole("row", { name: /Laptop/u }));
  expect(offlineRow.getByText(t("runtimeOffline"))).toBeTruthy();
  expect(offlineRow.getByText(t("runtimeDisconnectedOnDeparture"))).toBeTruthy();
  fireEvent.click(offlineRow.getByRole("button", { name: t("runtimeExpandMachine", { name: "Laptop" }) }));
  const disconnected = within(screen.getByRole("region", { name: t("runtimeMachineCliList", { name: "Laptop" }) }));
  expect(disconnected.getByText(t("runtimeDisconnectedOnDeparture"))).toBeTruthy();
  expect(disconnected.queryByRole("time")).toBeNull();
  expect(screen.queryByText(t("runtimeOfflineHidden", { count: 1 }))).toBeNull();
});

test("multi-CLI machines collapse into one row with overflow chip, local machine badge, and per-CLI offline deletion", async () => {
  const multiClis = [
    { ...runtime, id: "rt-1", cli_kind: "pi", cli_version: "1.6.1" },
    { ...runtime, id: "rt-2", cli_kind: "claude", cli_version: "2.1.0" },
    { ...runtime, id: "rt-3", cli_kind: "codex", cli_version: "0.42.0" },
    { ...runtime, id: "rt-4", cli_kind: "grok", cli_version: "1.0.92" },
    { ...runtime, id: "rt-5", cli_kind: "cursor", cli_version: "0.9.0", online: false },
  ];
  let stored = [...multiClis];
  const desktopState: DesktopState = {
    platform: "darwin",
    arch: "arm64",
    serverUrl: "https://baton.test",
    autoUpdateApp: true,
    launchAtLogin: false,
    notificationsEnabled: true,
    update: { status: "idle", currentVersion: "0.5.0", latestVersion: null, downloadPercent: null, checkedAt: null, error: null },
    daemon: {
      enabled: true, status: "running", pid: 1234, machineName: "Build station", browseRoot: "/",
      maxConcurrency: 4, workspaceId: workspace.id, binaryPath: null, error: null, logs: [],
    },
  };
  const bridge: DesktopBridge = {
    getState: vi.fn().mockResolvedValue(desktopState),
    subscribe: vi.fn().mockReturnValue(() => {}),
    updateConfig: vi.fn(),
    pickDirectory: vi.fn(),
    openPath: vi.fn(),
    restartDaemon: vi.fn(),
    checkForUpdates: vi.fn(),
    downloadUpdate: vi.fn(),
    quitAndInstallUpdate: vi.fn(),
    notify: vi.fn(),
  };

  const { writes } = mountSettings(
    <DesktopBridgeProvider bridge={bridge}><RuntimesPage /></DesktopBridgeProvider>,
    (path, method) => {
      if (path === "/api/agents") return Response.json({ agents: [] });
      if (method === "DELETE") {
        stored = stored.filter(item => item.id !== "rt-5");
        return Response.json({ deleted_runtime_id: "rt-5", unbound_agent_ids: [] });
      }
      return Response.json({ runtimes: stored });
    },
    "admin",
  );

  // Online-only view groups the 4 online CLIs into a single machine row with 本机 badge, stacked CLI logo tiles, and idle load.
  const row = await screen.findByRole("row", { name: /Build station/u });
  expect(screen.getAllByRole("row", { name: /Build station/u })).toHaveLength(1);
  expect(await within(row).findByText(t("runtimeThisMachine"))).toBeTruthy();
  expect(within(row).getByText(t("runtimeLoadIdle"))).toBeTruthy();
  expect(within(row).getByText("Pi")).toBeTruthy();
  expect(within(row).getByText("Claude Code")).toBeTruthy();
  expect(within(row).getByText("Codex")).toBeTruthy();
  expect(within(row).getByText("Grok")).toBeTruthy();
  expect(row.querySelector('[data-cli-logo="pi"]')).toBeTruthy();
  expect(row.querySelector('[data-cli-logo="claude"]')).toBeTruthy();
  expect(row.querySelector('[data-cli-logo="codex"]')).toBeTruthy();
  expect(row.querySelector('[data-cli-logo="grok"]')).toBeTruthy();
  expect(within(row).getByTitle("Claude Code 2.1.0")).toBeTruthy();

  // Showing offline adds the 5th CLI (+1 overflow chip) and auto-expands the machine so the offline CLI can be deleted.
  fireEvent.click(screen.getByLabelText(t("runtimeShowOffline")));
  expect(within(row).getByText(t("runtimeCliOverflow", { count: 1 }))).toBeTruthy();
  const detailRegion = within(screen.getByRole("region", { name: t("runtimeMachineCliList", { name: "Build station" }) }));
  const deleteCli = detailRegion.getByRole("button", {
    name: t("runtimeDeleteCliNamed", { name: "Build station", cli: cliKindLabel("cursor") }),
  });
  fireEvent.click(deleteCli);
  const confirm = within(screen.getByRole("dialog", { name: t("runtimeConfirmDelete") }));
  fireEvent.click(confirm.getByRole("button", { name: t("runtimeConfirmDelete") }));
  await vi.waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes).toEqual([{ path: "/api/runtimes/rt-5", method: "DELETE", body: undefined }]);
});

test("an empty workspace points to the connect dialog", async () => {
  mountSettings(<RuntimesPage />, () => Response.json({ runtimes: [] }));
  expect(await screen.findByText(t("runtimesEmpty"))).toBeTruthy();
  expect(screen.getByText(t("runtimesConnectHint"))).toBeTruthy();
  expect(screen.getByRole("button", { name: t("runtimeConnect") })).toBeTruthy();
  expect(screen.queryByLabelText(t("runtimeShowOffline"))).toBeNull();
  expect(screen.queryByRole("table")).toBeNull();
});

test("only offline runtimes shows the none-online state", async () => {
  mountSettings(<RuntimesPage />, () => Response.json({ runtimes: [offline] }));
  expect(await screen.findByText(t("runtimesNoneOnline"))).toBeTruthy();
  expect(screen.getByText(t("runtimesConnectHint"))).toBeTruthy();
  expect(screen.queryByRole("table")).toBeNull();
});

test("the connect dialog lists copyable commands and reports a newly online runtime", async () => {
  const writeText = vi.fn<(text: string) => Promise<void>>().mockResolvedValue(undefined);
  Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
  let runtimes = [runtime, offline];
  const { client } = mountSettings(<RuntimesPage />, () => Response.json({ runtimes }));
  fireEvent.click(await screen.findByRole("button", { name: t("runtimeConnect") }));
  const dialog = within(screen.getByRole("dialog", { name: t("runtimeConnect") }));

  const desktopLink = dialog.getByRole("link", { name: t("runtimeDownloadDesktop") });
  expect(desktopLink.getAttribute("href")).toBe(desktopReleasesUrl);
  expect(desktopLink.getAttribute("target")).toBe("_blank");

  const resolvedServerUrl = "https://baton.test";
  const codes = () => dialog.getAllByRole("listitem").map(item => item.querySelector("code")?.textContent);
  expect(codes()).toEqual(connectCommands({
    target: "this", appUrl: window.location.origin, slug: workspace.slug, serverUrl: resolvedServerUrl,
  }).map(step => step.command));
  fireEvent.click(dialog.getByRole("button", { name: t("runtimeConnectOther") }));
  const tokenSetup = `baton setup --server-url ${resolvedServerUrl} --token --workspace ${workspace.slug} --all-workspaces`;
  expect(codes()).toEqual([
    `curl -fsSL ${resolvedServerUrl}/api/cli/install.sh | sh`,
    tokenSetup,
  ]);
  expect(dialog.getByRole("link", { name: t("runtimeStepLoginTokenLink") }).getAttribute("href"))
    .toBe(`/${workspace.slug}/settings/tokens`);
  fireEvent.click(dialog.getByRole("button", { name: t("runtimeCopyCommand", { number: 2 }) }));
  expect(await dialog.findByText(t("runtimeCommandCopied"))).toBeTruthy();
  expect(writeText).toHaveBeenCalledWith(tokenSetup);

  const opsSummary = dialog.getByText(t("runtimeOpsTitle"));
  const opsDetails = opsSummary.closest("details");
  expect(opsDetails?.open).toBe(false);
  expect(opsDetails?.closest(".overflow-y-auto")).not.toBeNull();
  fireEvent.click(opsSummary);
  for (const [command, description] of [
    ["baton daemon status", t("runtimeOpsStatus")],
    ["baton daemon logs -f", t("runtimeOpsLogs")],
    ["baton daemon autostart enable", t("runtimeOpsAutostart")],
    ["baton daemon stop", t("runtimeOpsStop")],
  ] as const) {
    expect(within(opsDetails!).getByText(command)).toBeTruthy();
    expect(within(opsDetails!).getByText(description)).toBeTruthy();
  }

  const waiting = dialog.getByText(t("runtimeConnectWaiting"));
  expect(waiting.closest(".overflow-y-auto")).toBeNull();

  runtimes = [runtime, { ...offline, online: true }];
  await act(() => client.invalidateQueries({ queryKey: workKeys.runtimes(workspace.id) }));
  expect(await dialog.findByText(t("runtimeConnectSuccess", { name: "Laptop" }))).toBeTruthy();
  fireEvent.click(dialog.getByRole("button", { name: t("close") }));
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(screen.getByRole("row", { name: /Laptop/u })).toBeTruthy();
});

test("switching to Windows (PowerShell) in the connect dialog updates the install command", async () => {
  mountSettings(<RuntimesPage />, () => Response.json({ runtimes: [runtime] }));
  fireEvent.click(await screen.findByRole("button", { name: t("runtimeConnect") }));
  const dialog = within(screen.getByRole("dialog", { name: t("runtimeConnect") }));

  fireEvent.click(dialog.getByRole("button", { name: t("runtimeConnectOther") }));
  const codes = () => dialog.getAllByRole("listitem").map(item => item.querySelector("code")?.textContent);
  const resolvedServerUrl = "https://baton.test";
  expect(codes()).toEqual([
    `curl -fsSL ${resolvedServerUrl}/api/cli/install.sh | sh`,
    `baton setup --server-url ${resolvedServerUrl} --token --workspace ${workspace.slug} --all-workspaces`,
  ]);

  const windowsButton = dialog.getByRole("button", { name: t("runtimeConnectOsWindows") });
  expect(windowsButton.textContent).toBe("Windows (PowerShell)");
  fireEvent.click(windowsButton);

  expect(windowsButton.getAttribute("aria-pressed")).toBe("true");
  expect(dialog.getByRole("button", { name: t("runtimeConnectOsUnix") }).getAttribute("aria-pressed")).toBe("false");
  expect(codes()).toEqual([
    `irm ${resolvedServerUrl}/api/cli/install.ps1 | iex`,
    `baton setup --server-url ${resolvedServerUrl} --token --workspace ${workspace.slug} --all-workspaces`,
  ]);
  expect(dialog.getByText(t("runtimeStepInstallWindows"), { exact: false })).toBeTruthy();
});

test("runtimes that support local worktree mode carry a capability badge", async () => {
  const capable = { ...runtime, capabilities: { local_worktree: true, docker_sandbox: true } };
  const legacy = { ...offline, id: "runtime-3", machine_id: "machine-3", machine_name: "Old box", online: true };
  mountSettings(<RuntimesPage />, () => Response.json({ runtimes: [capable, legacy] }), "member");
  const capableRow = within(await screen.findByRole("row", { name: /Build station/u }));
  expect(capableRow.getByRole("rowheader").textContent).toContain(t("runtimeWorktreeCapable"));
  expect(capableRow.getByRole("rowheader").textContent).toContain(t("runtimeDockerSandboxCapable"));
  expect(capableRow.getByText("pi 1.6.1")).toBeTruthy();
  expect(within(screen.getByRole("row", { name: /Old box/u })).queryByText(t("runtimeWorktreeCapable"))).toBeNull();
  expect(within(screen.getByRole("row", { name: /Old box/u })).queryByText(t("runtimeDockerSandboxCapable"))).toBeNull();
});

const deleteLabel = (name: string) => t("runtimeDeleteNamed", { name });

function mountDeletion(role: "owner" | "admin" | "member", respondDelete?: () => Response, machineOwner = runtime.owner_user_id) {
  let runtimes = [runtime, offline].map(item => ({ ...item, owner_user_id: machineOwner }));
  const agents = [
    { ...activeAgent, runtime_id: offline.id },
    { ...archivedAgent, runtime_id: offline.id },
    { ...activeAgent, id: "elsewhere", name: "Other Bot", runtime_id: runtime.id },
  ];
  const mounted = mountSettings(<RuntimesPage />, (path, method) => {
    if (path === "/api/agents") return Response.json({ agents });
    if (method === "DELETE") {
      const response = respondDelete?.();
      if (response) return response;
      runtimes = runtimes.filter(item => item.id !== offline.id);
      return Response.json({ deleted_runtime_id: offline.id, unbound_agent_ids: [activeAgent.id, archivedAgent.id] });
    }
    return Response.json({ runtimes });
  }, role);
  return mounted;
}

test("admins delete an offline runtime after reviewing the agents bound to it", async () => {
  const { writes, fetch } = mountDeletion("admin");
  const online = await screen.findByRole("row", { name: /Build station/u });
  expect(screen.queryByRole("button", { name: deleteLabel("Laptop") })).toBeNull();
  expect(within(online).getByRole("button", { name: t("runtimeMachineActionsNamed", { name: "Build station" }) })).toBeTruthy();

  fireEvent.click(screen.getByLabelText(t("runtimeShowOffline")));
  expect(screen.getByText(t("runtimeActions"))).toBeTruthy();
  expect(within(screen.getByRole("row", { name: /Build station/u })).queryByRole("button", { name: /删除/u })).toBeNull();
  fireEvent.click(within(screen.getByRole("row", { name: /Laptop/u })).getByRole("button", { name: deleteLabel("Laptop") }));

  const dialog = within(screen.getByRole("dialog", { name: t("runtimeConfirmDelete") }));
  expect(dialog.getByText(t("runtimeDeleteWarning", { name: "Laptop" }))).toBeTruthy();
  const list = within(await dialog.findByRole("list", { name: t("runtimeDeleteAffectedAgents") }));
  const [first, second, ...rest] = list.getAllByRole("listitem").map(item => within(item));
  expect(rest).toEqual([]);
  expect(first?.getByText(activeAgent.name)).toBeTruthy();
  expect(first?.queryByText(t("agentArchived"))).toBeNull();
  expect(second?.getByText(archivedAgent.name)).toBeTruthy();
  expect(second?.getByText(t("agentArchived"))).toBeTruthy();
  expect(dialog.queryByText("Other Bot")).toBeNull();
  expect(dialog.getByText(t("runtimeDeleteRestartNote"))).toBeTruthy();
  expect(fetch.mock.calls.some(([url]) => String(url).endsWith("/api/agents?include_archived=true"))).toBe(true);

  fireEvent.click(dialog.getByRole("button", { name: t("runtimeConfirmDelete") }));
  await vi.waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes).toEqual([{ path: `/api/runtimes/${offline.id}`, method: "DELETE", body: undefined }]);
  await vi.waitFor(() => expect(screen.queryByRole("row", { name: /Laptop/u })).toBeNull());
  expect(screen.getByRole("row", { name: /Build station/u })).toBeTruthy();
});

test("deleting a runtime with no bound agents says nothing is affected", async () => {
  mountSettings(<RuntimesPage />, path => path === "/api/agents"
    ? Response.json({ agents: [activeAgent] })
    : Response.json({ runtimes: [runtime, offline] }));
  fireEvent.click(await screen.findByLabelText(t("runtimeShowOffline")));
  fireEvent.click(screen.getByRole("button", { name: deleteLabel("Laptop") }));
  const dialog = within(screen.getByRole("dialog", { name: t("runtimeConfirmDelete") }));
  expect(await dialog.findByText(t("runtimeDeleteNoAgents"))).toBeTruthy();
  expect(dialog.queryByRole("list")).toBeNull();
});

test("members never see the delete action, even for offline runtimes", async () => {
  mountDeletion("member", undefined, "bob");
  fireEvent.click(await screen.findByLabelText(t("runtimeShowOffline")));
  expect(screen.getByRole("row", { name: /Laptop/u })).toBeTruthy();
  expect(screen.queryByRole("button", { name: deleteLabel("Laptop") })).toBeNull();
  expect(screen.queryByText(t("runtimeActions"))).toBeNull();
});

test.each([
  ["runtime_online", "errorRuntimeOnline"],
  ["runtime_in_use", "errorRuntimeInUse"],
] as const)("a %s conflict keeps the dialog open with an explanation", async (code, message) => {
  const { writes } = mountDeletion("owner", () => failure(code));
  fireEvent.click(await screen.findByLabelText(t("runtimeShowOffline")));
  fireEvent.click(screen.getByRole("button", { name: deleteLabel("Laptop") }));
  const dialog = within(screen.getByRole("dialog", { name: t("runtimeConfirmDelete") }));
  await dialog.findByRole("list", { name: t("runtimeDeleteAffectedAgents") });
  fireEvent.click(dialog.getByRole("button", { name: t("runtimeConfirmDelete") }));
  expect((await dialog.findByRole("alert")).textContent).toBe(t(message));
  expect(writes).toHaveLength(1);
  expect(screen.getByRole("row", { name: /Laptop/u })).toBeTruthy();
});

test("the providers toggle inspects any online runtime without adding buttons to its row", async () => {
  const second = { ...offline, id: "runtime-3", machine_id: "machine-3", machine_name: "GPU box", online: true };
  const probes: string[] = [];
  mountSettings(<RuntimesPage />, (path, _method, _body, search) => {
    if (path.endsWith("/providers")) {
      probes.push(`${path}?${search}`);
      return Response.json({
        checked_at: timestamp, default_model: "claude/sonnet",
        providers: path.includes(second.id) ? [] : [
          { provider: "claude", status: "ready", auth_type: "oauth", expires_at: "2026-12-28T00:00:00Z", model_count: 3 },
          { provider: "openai", status: "not_ready", reason: "credentials_not_configured" },
        ],
      });
    }
    return Response.json({ runtimes: [runtime, offline, second] });
  }, "member");
  const toggle = await screen.findByRole("button", { name: t("runtimeProvidersShow") });
  const buildRow = within(screen.getByRole("row", { name: /Build station/u }));
  expect(buildRow.getByRole("button", { name: t("runtimeExpandMachine", { name: "Build station" }) }).getAttribute("aria-expanded")).toBe("false");
  expect(buildRow.queryByRole("button", { name: t("runtimeDelete") })).toBeNull();
  expect(toggle.getAttribute("aria-expanded")).toBe("false");
  expect(probes).toEqual([]);

  fireEvent.click(toggle);
  expect(screen.getByRole("button", { name: t("runtimeProvidersHide") }).getAttribute("aria-expanded")).toBe("true");
  const panel = within(screen.getByRole("region", { name: t("runtimeProvidersTitle") }));
  const list = within(await panel.findByRole("list", { name: t("runtimeProvidersList") }));
  const [claude, openai] = list.getAllByRole("listitem").map(item => within(item));
  expect(claude?.getByText("claude")).toBeTruthy();
  expect(claude?.getByText(t("runtimeProviderReady"))).toBeTruthy();
  expect(claude?.getByText(t("runtimeProviderAuthOauth"))).toBeTruthy();
  expect(openai?.getByText(t("runtimeProviderNotReady"))).toBeTruthy();
  expect(openai?.getByText(t("runtimeProviderReasonNotConfigured"))).toBeTruthy();
  expect(panel.getByText("claude/sonnet")).toBeTruthy();

  // Offline runtimes cannot be probed, so they are not offered.
  const select = panel.getByLabelText(t("runtimeProvidersSelect"));
  expect([...select.querySelectorAll("option")].map(option => option.value)).toEqual([runtime.id, second.id]);
  fireEvent.change(select, { target: { value: second.id } });
  expect(await panel.findByText(t("runtimeProvidersEmpty"))).toBeTruthy();
  expect(probes).toEqual([`/api/runtimes/${runtime.id}/providers?`, `/api/runtimes/${second.id}/providers?`]);

  fireEvent.click(screen.getByRole("button", { name: t("runtimeProvidersHide") }));
  expect(screen.queryByRole("region", { name: t("runtimeProvidersTitle") })).toBeNull();
});

test("the providers toggle is hidden when no runtime is online", async () => {
  mountSettings(<RuntimesPage />, () => Response.json({ runtimes: [offline] }));
  expect(await screen.findByText(t("runtimesNoneOnline"))).toBeTruthy();
  expect(screen.queryByRole("button", { name: t("runtimeProvidersShow") })).toBeNull();
});

test("known CLI kinds map to product names and tints; unknown kinds pass through neutrally", () => {
  expect(["pi", "claude", "codex", "grok", "another-adapter"].map(kind => [cliKindLabel(kind), cliKindTone(kind)])).toEqual([
    ["Pi", "info"], ["Claude Code", "warning"], ["Codex", "success"], ["Grok", "accent"], ["another-adapter", "neutral"],
  ]);
});

test("every known engine has its own non-neutral tint", () => {
  const tones = ["pi", "claude", "codex", "grok"].map(cliKindTone);
  expect(tones).not.toContain("neutral");
  expect(new Set(tones).size).toBe(tones.length);
});

test("each runtime shows a tinted engine badge with its version while keeping the raw identity accessible", async () => {
  const engines = [
    { ...runtime, id: "runtime-pi", machine_id: "machine-pi", machine_name: "Pi box" },
    { ...runtime, id: "runtime-claude", machine_id: "machine-claude", machine_name: "Claude box", cli_kind: "claude", cli_version: "2.1.0" },
    { ...runtime, id: "runtime-codex", machine_id: "machine-codex", machine_name: "Codex box", cli_kind: "codex", cli_version: "0.42.0" },
    { ...runtime, id: "runtime-grok", machine_id: "machine-grok", machine_name: "Grok box", cli_kind: "grok", cli_version: "1.0.92" },
  ];
  mountSettings(<RuntimesPage />, () => Response.json({ runtimes: engines }), "member");
  const expected = [
    ["Pi box", "Pi", "1.6.1", "pi 1.6.1", "text-info-ink"],
    ["Claude box", "Claude Code", "2.1.0", "claude 2.1.0", "text-warning-ink"],
    ["Codex box", "Codex", "0.42.0", "codex 0.42.0", "text-success-ink"],
    ["Grok box", "Grok", "1.0.92", "grok 1.0.92", "text-accent-ink"],
  ] as const;
  for (const [machine, label, version, raw, tint] of expected) {
    const row = within(await screen.findByRole("row", { name: new RegExp(machine, "u") }));
    const cell = row.getByRole("cell", { name: raw });
    expect(within(cell).getByText(label).className).toContain(tint);
    expect(within(cell).getByText(version)).toBeTruthy();
    expect(row.getByRole("button", { name: t("runtimeExpandMachine", { name: machine }) })).toBeTruthy();
    expect(row.queryByRole("button", { name: t("runtimeDelete") })).toBeNull();
  }
});

test("CLILogo gives every supported CLI its own mark and falls back cleanly for unknown kinds", () => {
  const kinds = [
    ["claude", "claude"],
    ["claude_code", "claude"],
    ["codex", "codex"],
    ["openai", "codex"],
    ["antigravity", "antigravity"],
    ["cursor", "cursor"],
    ["cursor_cli", "cursor"],
    ["grok", "grok"],
    ["xai", "grok"],
    ["kimi", "kimi"],
    ["Kimi Code", "kimi"],
    ["opencode", "opencode"],
    ["pi", "pi"],
    ["omp", "pi"],
    ["gemini", "gemini"],
    ["gemini-cli", "gemini"],
    ["qoder", "qoder"],
    ["qoderclicn", "qoder"],
    ["kiro", "kiro"],
    ["cline", "cline"],
    ["hermes", "hermes"],
    ["openclaw", "openclaw"],
    ["zeroclaw", "generic"],
    ["praisonai", "praisonai"],
    ["qwen", "qwen"],
    ["qwenpaw", "qwenpaw"],
    ["copilot", "copilot"],
    ["amp", "amp"],
    ["custom-cli", "generic"],
  ] as const;

  const { container } = mountSettings(
    <div>
      {kinds.map(([cli], idx) => (
        <CLILogo key={`${cli}-${idx}`} cli={cli} size="sm" />
      ))}
    </div>,
    () => Response.json({ runtimes: [] }),
  );

  const svgs = [...container.querySelectorAll("svg[data-cli-logo]")];
  expect(svgs).toHaveLength(kinds.length);
  for (let i = 0; i < kinds.length; i += 1) {
    const svg = svgs[i]!;
    expect(svg.getAttribute("data-cli-logo")).toBe(kinds[i]![1]);
    expect(svg.getAttribute("aria-hidden")).toBe("true");
    expect(svg.querySelector("text, title")).toBeNull();
  }
  const drawings = new Map<string, string>();
  for (const svg of svgs) drawings.set(svg.getAttribute("data-cli-logo")!, svg.innerHTML);
  expect(new Set(drawings.values()).size).toBe(drawings.size);
});

test("ConnectRuntimeDialog inside desktop shows built-in daemon notice and hides redundant download CTA", async () => {
  const { DesktopBridgeProvider } = await import("../platform/desktop-bridge");
  const { ConnectRuntimeDialog } = await import("./connect-runtime-dialog");
  const desktopState = {
    platform: "darwin" as const,
    arch: "arm64",
    serverUrl: "https://baton.test",
    autoUpdateApp: true,
    launchAtLogin: false,
    notificationsEnabled: true,
    update: { status: "idle" as const, currentVersion: "0.7.0", latestVersion: null, downloadPercent: null, checkedAt: null, error: null },
    daemon: {
      enabled: true, status: "running" as const, pid: 1001, machineName: "Mac", browseRoot: "/tmp",
      maxConcurrency: 4, workspaceId: "one", binaryPath: "/usr/local/bin/baton", error: null, logs: [],
    },
  };
  const bridge = {
    getState: async () => desktopState,
    subscribe: () => () => undefined,
    updateConfig: async () => desktopState,
    pickDirectory: async () => null,
    openPath: async () => undefined,
    restartDaemon: async () => desktopState,
    checkForUpdates: async () => desktopState,
    downloadUpdate: async () => desktopState,
    quitAndInstallUpdate: async () => undefined,
    notify: async () => true,
  };

  mountSettings(
    <DesktopBridgeProvider bridge={bridge}>
      <ConnectRuntimeDialog knownOnline={new Set()} onClose={() => undefined} />
    </DesktopBridgeProvider>,
    () => Response.json({ runtimes: [] }),
  );

  const dialog = await screen.findByRole("dialog", { name: t("runtimeConnect") });
  expect(await within(dialog).findByText(t("runtimeDesktopBuiltInNotice"))).toBeTruthy();
  expect(within(dialog).queryByRole("link", { name: t("runtimeDownloadDesktop") })).toBeNull();
});
