import { act, screen, waitFor, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { format, t } from "../i18n";
import { failure } from "../settings/settings-test-support";
import { click, fill, workspace } from "../test-support";
import { ProjectPage } from "./project-page";
import { mountProject, project, repository, resourcesPath } from "./project-test-support";

const timestamp = "2026-11-27T00:00:00Z";
const runtime = {
  id: "runtime-1", workspace_id: workspace.id, owner_user_id: "alice",
  machine_id: "machine-1", machine_name: "Build station", cli_kind: "pi", cli_version: "1.6.1",
  max_concurrency: 20, boot_id: "boot", generation: 1, last_heartbeat_at: timestamp,
  created_at: timestamp, updated_at: timestamp, online: true,
};
const other = { ...runtime, id: "runtime-2", machine_id: "machine-2", machine_name: "Laptop" };
const duplicate = { ...runtime, id: "duplicate", machine_name: "Duplicate runtime" };
const offline = { ...runtime, id: "offline", machine_id: "offline", machine_name: "Offline machine", online: false };
const browsePath = (id = runtime.id) => `/api/runtimes/${id}/browse-dirs`;
const home = "/home/alice";
const child = `${home}/Source`;
const otherChild = `${home}/Docs`;
const choose = () => screen.getByRole("button", { name: t("projectChooseCurrentDirectory") });

function directory(current_path: string, parent_path = "", entries: string[] = [], truncated = false) {
  return Response.json({
    current_path, parent_path, home_path: home, truncated,
    entries: entries.map(path => ({ name: path.split("/").at(-1), path })),
  });
}

async function openPicker() {
  await screen.findByRole("button", { name: t("projectAddLocalDirectory") });
  click(t("projectAddLocalDirectory"));
  return within(await screen.findByRole("dialog", { name: t("projectAddLocalDirectory") }));
}

test("directory picker deduplicates machines, goes down and up, and saves the canonical path", async () => {
  const ref = { machine_id: runtime.machine_id, path: child, mode: "in_place" };
  let added = false;
  const resource = { ...repository, kind: "local_directory", label: "Checkout", ref };
  const { writes } = mountProject(<ProjectPage id={project.id} />, (path, method, body) => {
    if (path === "/api/runtimes") return Response.json({ runtimes: [runtime, duplicate, offline] });
    if (path === browsePath()) {
      if (JSON.stringify(body) === JSON.stringify({ path: child })) return directory(child, home);
      return directory(home, home, [child], true);
    }
    if (path === resourcesPath && method === "POST") {
      added = true;
      return Response.json(resource, { status: 201 });
    }
    if (path === resourcesPath && added) return Response.json({ resources: [resource] });
  });
  const dialog = await openPicker();
  const machinePicker = within(await dialog.findByLabelText(t("projectMachine")));
  expect(machinePicker.getAllByRole("option").map(option => option.textContent?.trim())).toEqual([
    t("projectChooseMachine"),
    format(t("agentRuntimeOption"), { name: runtime.machine_name, status: t("runtimeOnline") }),
  ]);
  fill(t("projectMachine"), runtime.id);
  await dialog.findByText(home);
  expect(dialog.getByText(t("projectDirectoryTruncated"))).toBeTruthy();
  expect(dialog.queryByRole("button", { name: t("projectDirectoryParent") })).toBeNull();
  click("Source");
  await dialog.findByText(child);
  expect(dialog.getByText(t("projectDirectoryEmpty"))).toBeTruthy();
  click(t("projectDirectoryParent"));
  await dialog.findByText(home);
  click("Source");
  await dialog.findByText(child);
  fill(t("projectResourceLabel"), "  Checkout  ");
  click(t("projectChooseCurrentDirectory"));
  await screen.findByText("Checkout");
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(writes).toEqual([
    { method: "POST", path: browsePath(), body: {} },
    ...[child, home, child].map(path => ({ method: "POST", path: browsePath(), body: { path } })),
    { method: "POST", path: resourcesPath, body: { kind: "local_directory", label: "Checkout", ref } },
  ]);
});

test("late directory and machine responses cannot change or save the latest selection", async () => {
  const requests: Array<(response: Response) => void> = [];
  const latest = "/home/laptop";
  const ref = { machine_id: other.machine_id, path: latest, mode: "in_place" };
  const { writes } = mountProject(<ProjectPage id={project.id} />, (path, method, body) => {
    if (path === "/api/runtimes") return Response.json({ runtimes: [runtime, other] });
    if (path === browsePath()) {
      if (JSON.stringify(body) === "{}") return directory(home, "", [child, otherChild]);
      return new Promise<Response>(resolve => { requests.push(resolve); });
    }
    if (path === browsePath(other.id)) return directory(latest);
    if (path === resourcesPath && method === "POST") return Response.json({
      ...repository, kind: "local_directory", label: "", ref,
    });
  });
  const dialog = await openPicker();
  await dialog.findByLabelText(t("projectMachine"));
  fill(t("projectMachine"), runtime.id);
  await dialog.findByText(home);
  click("Source");
  click("Docs");
  expect(choose()).toHaveProperty("disabled", true);
  await waitFor(() => expect(requests).toHaveLength(2));
  await act(async () => { requests[0]?.(directory(child, home)); });
  expect(dialog.queryByText(child)).toBeNull();
  expect(choose()).toHaveProperty("disabled", true);

  fill(t("projectMachine"), other.id);
  await dialog.findByText(latest);
  await act(async () => { requests[1]?.(directory(otherChild, home)); });
  expect(dialog.getByText(latest)).toBeTruthy();
  expect(dialog.queryByText(otherChild)).toBeNull();
  click(t("projectChooseCurrentDirectory"));
  await waitFor(() => expect(writes.at(-1)).toEqual({
    method: "POST", path: resourcesPath, body: { kind: "local_directory", ref },
  }));
});

test("directory picker reports an offline machine and can retry the browse", async () => {
  let reachable = false;
  const { writes } = mountProject(<ProjectPage id={project.id} />, path => {
    if (path === "/api/runtimes") return Response.json({ runtimes: [runtime] });
    if (path === browsePath()) return reachable ? directory(home) : failure("runtime_offline", 503);
  });
  const dialog = await openPicker();
  await dialog.findByLabelText(t("projectMachine"));
  fill(t("projectMachine"), runtime.id);
  expect((await dialog.findByRole("alert")).textContent).toBe(t("errorRuntimeOffline"));
  expect(choose()).toHaveProperty("disabled", true);
  expect(writes).toHaveLength(1);
  reachable = true;
  click(t("retry"));
  await dialog.findByText(home);
  expect(choose()).toHaveProperty("disabled", false);
});

test("directory picker tells users how to start a daemon when every machine is offline", async () => {
  mountProject(<ProjectPage id={project.id} />, path => path === "/api/runtimes" ?
    Response.json({ runtimes: [offline] }) : undefined);
  const dialog = await openPicker();
  expect(await dialog.findByText(t("projectNoOnlineMachines"))).toBeTruthy();
  expect(dialog.getByText(format(t("runtimesStartHint"), { command: "baton daemon start" }))).toBeTruthy();
  expect(choose()).toHaveProperty("disabled", true);
});
