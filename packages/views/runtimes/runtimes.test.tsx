import { RuntimeSchema, workKeys } from "@baton/core";
import { act, fireEvent, screen, within } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { format, t } from "../i18n";
import { mountSettings } from "../settings/settings-test-support";
import { workspace } from "../test-support";
import { connectCommands, newOnlineRuntime, onlineRuntimeIds } from "./connect-commands";
import { RuntimesPage } from "./runtimes-page";

const timestamp = "2026-11-27T00:00:00Z";
const runtime = {
  id: "runtime-1", workspace_id: workspace.id, owner_user_id: "alice",
  machine_id: "machine-1", machine_name: "Build station", cli_kind: "pi", cli_version: "1.6.1",
  max_concurrency: 20, boot_id: "boot", generation: 1, last_heartbeat_at: timestamp,
  created_at: timestamp, updated_at: timestamp, online: true,
};
const offline = { ...runtime, id: "runtime-2", machine_id: "machine-2", machine_name: "Laptop", online: false };

const commands = (input: Parameters<typeof connectCommands>[0]) => connectCommands(input).map(step => step.command);

test("this machine on the default web address only needs login, workspace and daemon", () => {
  expect(commands({ target: "this", appUrl: "http://127.0.0.1:3000/", slug: "acme", serverUrl: "<api>" })).toEqual([
    "baton login", "baton workspace use acme", "baton daemon start",
  ]);
});

test("this machine on a custom web address sets app_url and server_url first", () => {
  expect(connectCommands({ target: "this", appUrl: "http://127.0.0.1:3001/", slug: "acme", serverUrl: "<api>" })).toEqual([
    { kind: "appUrl", command: "baton config set app_url http://127.0.0.1:3001" },
    { kind: "serverUrl", command: "baton config set server_url <api>" },
    { kind: "login", command: "baton login" },
    { kind: "workspace", command: "baton workspace use acme" },
    { kind: "daemon", command: "baton daemon start" },
  ]);
});

test("another machine always sets server_url and signs in with a token", () => {
  for (const appUrl of ["http://127.0.0.1:3000", "https://baton.example.test"]) {
    expect(commands({ target: "other", appUrl, slug: "acme", serverUrl: "https://api.example.test/" })).toEqual([
      "baton config set server_url https://api.example.test", "baton login --token",
      "baton workspace use acme", "baton daemon start",
    ]);
  }
});

test("a runtime counts as newly connected only if it is online and was not online before", () => {
  const [first, second] = [RuntimeSchema.parse(runtime), RuntimeSchema.parse(offline)];
  const known = onlineRuntimeIds([first, second]);
  expect([...known]).toEqual(["runtime-1"]);
  expect(newOnlineRuntime([first, second], known)).toBeUndefined();
  expect(newOnlineRuntime([first, { ...second, online: true }], known)?.id).toBe("runtime-2");
});

test("members see online runtimes with metadata; offline ones are hidden until shown", async () => {
  mountSettings(<RuntimesPage />, () => Response.json({ runtimes: [runtime, offline] }), "member");
  const onlineRow = within(await screen.findByRole("row", { name: /Build station/u }));
  expect(onlineRow.getByText(runtime.machine_id)).toBeTruthy();
  expect(onlineRow.getByText("pi 1.6.1")).toBeTruthy();
  expect(onlineRow.getByText("20")).toBeTruthy();
  expect(onlineRow.getByText(t("runtimeOnline"))).toBeTruthy();
  expect(onlineRow.getByRole("time").getAttribute("datetime")).toBe(timestamp);
  expect(screen.queryByRole("row", { name: /Laptop/u })).toBeNull();
  expect(screen.getByText(format(t("runtimeOfflineHidden"), { count: 1 }))).toBeTruthy();

  fireEvent.click(screen.getByLabelText(t("runtimeShowOffline")));
  const offlineRow = within(screen.getByRole("row", { name: /Laptop/u }));
  expect(offlineRow.getByText(t("runtimeOffline"))).toBeTruthy();
  expect(screen.queryByText(format(t("runtimeOfflineHidden"), { count: 1 }))).toBeNull();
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

  const codes = () => dialog.getAllByRole("listitem").map(item => item.querySelector("code")?.textContent);
  expect(codes()).toEqual(connectCommands({
    target: "this", appUrl: window.location.origin, slug: workspace.slug, serverUrl: t("runtimeServerUrlPlaceholder"),
  }).map(step => step.command));
  fireEvent.click(dialog.getByRole("button", { name: t("runtimeConnectOther") }));
  expect(codes()).toEqual([
    `baton config set server_url ${t("runtimeServerUrlPlaceholder")}`, "baton login --token",
    `baton workspace use ${workspace.slug}`, "baton daemon start",
  ]);
  expect(dialog.getByRole("link", { name: t("runtimeStepLoginTokenLink") }).getAttribute("href"))
    .toBe(`/${workspace.slug}/settings/tokens`);
  fireEvent.click(dialog.getByRole("button", { name: format(t("runtimeCopyCommand"), { number: 3 }) }));
  expect(await dialog.findByText(t("runtimeCommandCopied"))).toBeTruthy();
  expect(writeText).toHaveBeenCalledWith(`baton workspace use ${workspace.slug}`);
  expect(dialog.getByText(t("runtimeConnectWaiting"))).toBeTruthy();

  runtimes = [runtime, { ...offline, online: true }];
  await act(() => client.invalidateQueries({ queryKey: workKeys.runtimes(workspace.id) }));
  expect(await dialog.findByText(format(t("runtimeConnectSuccess"), { name: "Laptop" }))).toBeTruthy();
  fireEvent.click(dialog.getByRole("button", { name: t("close") }));
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(screen.getByRole("row", { name: /Laptop/u })).toBeTruthy();
});

test("runtimes that support local worktree mode carry a capability badge", async () => {
  const capable = { ...runtime, capabilities: { local_worktree: true } };
  const legacy = { ...offline, id: "runtime-3", machine_id: "machine-3", machine_name: "Old box", online: true };
  mountSettings(<RuntimesPage />, () => Response.json({ runtimes: [capable, legacy] }), "member");
  const capableRow = within(await screen.findByRole("row", { name: /Build station/u }));
  expect(capableRow.getByRole("rowheader").textContent).toContain(t("runtimeWorktreeCapable"));
  expect(capableRow.getByText("pi 1.6.1")).toBeTruthy();
  expect(within(screen.getByRole("row", { name: /Old box/u })).queryByText(t("runtimeWorktreeCapable"))).toBeNull();
});
