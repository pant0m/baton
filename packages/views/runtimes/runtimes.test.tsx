import { screen, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { format, t } from "../i18n";
import { mountSettings } from "../settings/settings-test-support";
import { workspace } from "../test-support";
import { RuntimesPage } from "./runtimes-page";

const timestamp = "2026-11-27T00:00:00Z";
const runtime = {
  id: "runtime-1", workspace_id: workspace.id, owner_user_id: "alice",
  machine_id: "machine-1", machine_name: "Build station", cli_kind: "pi", cli_version: "1.6.1",
  max_concurrency: 20, boot_id: "boot", generation: 1, last_heartbeat_at: timestamp,
  created_at: timestamp, updated_at: timestamp, online: true,
};

test("members can see online and offline runtimes, metadata, and last heartbeat", async () => {
  const offline = { ...runtime, id: "runtime-2", machine_id: "machine-2", machine_name: "Laptop", online: false };
  mountSettings(<RuntimesPage />, () => Response.json({ runtimes: [runtime, offline] }), "member");
  const onlineRow = within(await screen.findByRole("row", { name: /Build station/u }));
  expect(onlineRow.getByText(runtime.machine_id)).toBeTruthy();
  expect(onlineRow.getByText("pi 1.6.1")).toBeTruthy();
  expect(onlineRow.getByText("20")).toBeTruthy();
  expect(onlineRow.getByText(t("runtimeOnline"))).toBeTruthy();
  expect(onlineRow.getByRole("time").getAttribute("datetime")).toBe(timestamp);
  const offlineRow = within(screen.getByRole("row", { name: /Laptop/u }));
  expect(offlineRow.getByText(t("runtimeOffline"))).toBeTruthy();
  expect(screen.queryByRole("button")).toBeNull();
});

test("an empty workspace shows the daemon start command", async () => {
  mountSettings(<RuntimesPage />, () => Response.json({ runtimes: [] }));
  expect(await screen.findByText(t("runtimesEmpty"))).toBeTruthy();
  expect(screen.getByText(format(t("runtimesStartHint"), { command: "baton daemon start" }))).toBeTruthy();
  expect(screen.queryByRole("table")).toBeNull();
});
