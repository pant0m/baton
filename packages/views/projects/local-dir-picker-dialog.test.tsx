import { RuntimeListSchema, setCurrentWorkspace, workKeys } from "@baton/core";
import { onlineManager } from "@tanstack/react-query";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { t } from "../i18n";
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

function directory(current_path: string, parent_path = "", entries: string[] = [], truncated = false, is_git_repo = false) {
  return Response.json({
    current_path, parent_path, home_path: home, truncated, is_git_repo,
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
    t("agentRuntimeOption", { name: runtime.machine_name, status: t("runtimeOnline") }),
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
  expect(dialog.getByText(t("runtimesStartHint", { command: "baton daemon start" }))).toBeTruthy();
  expect(choose()).toHaveProperty("disabled", true);
});

test.each(["ready", "pending", "disconnect"] as const)("invalidates a %s selection when a runtime changes", async state => {
  let resolveBrowse!: (response: Response) => void;
  const pending = new Promise<Response>(resolve => { resolveBrowse = resolve; });
  const fresh = "/home/new-root";
  const { client, writes } = mountProject(<ProjectPage id={project.id} />, path => {
    if (path === "/api/runtimes") return Response.json({ runtimes: [runtime] });
    if (path === browsePath()) {
      return writes.length > 1 ? directory(fresh) : state === "pending" ? pending : directory(home);
    }
  });
  const dialog = await openPicker();
  await dialog.findByLabelText(t("projectMachine"));
  fill(t("projectMachine"), runtime.id);
  if (state === "pending") await dialog.findByText(t("projectDirectoryBrowsing"));
  else await dialog.findByText(home);
  const key = workKeys.runtimes(workspace.id);
  if (state === "disconnect") {
    await act(async () => { client.setQueryData(key, RuntimeListSchema.parse({ runtimes: [{ ...runtime, online: false }] })); });
    await dialog.findByText(t("errorRuntimeOffline"));
  }
  const generation = state === "disconnect" ? runtime.generation : runtime.generation + 1;
  await act(async () => { client.setQueryData(key, RuntimeListSchema.parse({ runtimes: [{ ...runtime, generation }] })); });
  await act(async () => { resolveBrowse(directory(home)); });
  await waitFor(() => expect(dialog.queryByText(home)).toBeNull());
  expect(choose()).toHaveProperty("disabled", true);
  click(t("projectDirectoryBrowseAgain"));
  await dialog.findByText(fresh);
  expect(choose()).toHaveProperty("disabled", false);
});

test("manual browse selects only a verified canonical path", async () => {
  const { writes } = mountProject(<ProjectPage id={project.id} />, (path, _method, body) => {
    if (path === "/api/runtimes") return Response.json({ runtimes: [runtime] });
    if (path === browsePath()) {
      if (JSON.stringify(body) === JSON.stringify({ path: "/missing" })) return failure("not_found", 404);
      if (JSON.stringify(body) === JSON.stringify({ path: "/unlisted" })) return directory("/canonical");
      return directory(home, "", [], true);
    }
    if (path === resourcesPath && body) return Response.json({ ...repository, kind: "local_directory",
      ref: { machine_id: runtime.machine_id, path: "/canonical", mode: "in_place" } });
  });
  const dialog = await openPicker();
  await dialog.findByLabelText(t("projectMachine"));
  fill(t("projectMachine"), runtime.id);
  await dialog.findByText(home);
  fill(t("projectDirectoryManualPath"), "/missing");
  expect(choose()).toHaveProperty("disabled", true);
  click(t("projectDirectoryBrowsePath"));
  await dialog.findByText(t("errorNotFound"));
  expect(choose()).toHaveProperty("disabled", true);
  fill(t("projectDirectoryManualPath"), "/unlisted");
  click(t("projectDirectoryBrowsePath"));
  await dialog.findByText("/canonical");
  click(t("projectChooseCurrentDirectory"));
  await waitFor(() => expect(writes.at(-1)).toMatchObject({
    path: resourcesPath, body: { ref: { path: "/canonical" } },
  }));
});

test("a folder save waiting for dispatch cannot cross a workspace switch", async () => {
  const { client, writes } = mountProject(<ProjectPage id={project.id} />, path => {
    if (path === "/api/runtimes") return Response.json({ runtimes: [runtime] });
    if (path === browsePath()) return directory(home);
  });
  const dialog = await openPicker();
  await dialog.findByLabelText(t("projectMachine"));
  fill(t("projectMachine"), runtime.id);
  await dialog.findByText(home);
  onlineManager.setOnline(false);
  const unsubscribe = client.getMutationCache().subscribe(event => {
    if (event.type === "added") setCurrentWorkspace("other", "other");
  });
  try {
    click(t("projectChooseCurrentDirectory"));
    await act(async () => { onlineManager.setOnline(true); await client.resumePausedMutations(); });
    expect(writes.map(write => write.path)).toEqual([browsePath()]);
  } finally {
    unsubscribe();
    setCurrentWorkspace(workspace.slug, workspace.id);
    onlineManager.setOnline(true);
  }
});

test("saving a directory refreshes resources even while the initial empty read is pending", async () => {
  const ref = { machine_id: runtime.machine_id, path: home, mode: "in_place" };
  const resource = { ...repository, kind: "local_directory", label: "Saved checkout", ref };
  let releaseInitial: ((response: Response) => void) | undefined;
  let saved = false;
  let reads = 0;
  mountProject(<ProjectPage id={project.id} />, (path, method) => {
    if (path === "/api/runtimes") return Response.json({ runtimes: [runtime] });
    if (path === browsePath()) return directory(home);
    if (path === resourcesPath && method === "POST") {
      saved = true;
      return Response.json(resource, { status: 201 });
    }
    if (path === resourcesPath) {
      reads++;
      if (reads === 1) return new Promise<Response>(resolve => { releaseInitial = resolve; });
      return Response.json({ resources: saved ? [resource] : [] });
    }
  });
  const dialog = await openPicker();
  await dialog.findByLabelText(t("projectMachine"));
  fill(t("projectMachine"), runtime.id);
  await dialog.findByText(home);
  click(t("projectChooseCurrentDirectory"));
  await waitFor(() => expect(saved).toBe(true));
  await act(async () => { releaseInitial?.(Response.json({ resources: [] })); });
  await screen.findByText(resource.label);
  expect(reads).toBe(2);
  expect(screen.queryByRole("dialog")).toBeNull();
});

test("directory picker preselects worktree on git repos when runtime supports it and blocks unsupported runtimes", async () => {
  const capable = { ...runtime, capabilities: { local_worktree: true } };
  const legacy = { ...other, capabilities: { local_worktree: false } };
  const ref = { machine_id: capable.machine_id, path: child, mode: "worktree" };
  const { writes } = mountProject(<ProjectPage id={project.id} />, (path, method, body) => {
    if (path === "/api/runtimes") return Response.json({ runtimes: [capable, legacy] });
    if (path === browsePath(capable.id)) {
      if (JSON.stringify(body) === JSON.stringify({ path: child })) return directory(child, home, [], false, true);
      return directory(home, "", [child], false, false);
    }
    if (path === browsePath(legacy.id)) return directory("/home/legacy", "", [], false, true);
    if (path === resourcesPath && method === "POST") {
      return Response.json({ ...repository, kind: "local_directory", label: "", ref }, { status: 201 });
    }
  });
  const dialog = await openPicker();
  await dialog.findByLabelText(t("projectMachine"));
  fill(t("projectMachine"), legacy.id);
  await dialog.findByText("/home/legacy");
  expect(dialog.getByText(t("projectWorktreeUnsupportedHint"))).toBeTruthy();
  const legacyWorktree = dialog.getByRole("radio", { name: new RegExp(t("projectWorktree"), "u") }) as HTMLInputElement;
  expect(legacyWorktree.disabled).toBe(true);
  expect(legacyWorktree.checked).toBe(false);

  fill(t("projectMachine"), capable.id);
  await dialog.findByText(home);
  const inPlaceRadio = dialog.getByRole("radio", { name: new RegExp(t("projectInPlace"), "u") }) as HTMLInputElement;
  const worktreeRadio = dialog.getByRole("radio", { name: new RegExp(t("projectWorktree"), "u") }) as HTMLInputElement;
  expect(inPlaceRadio.checked).toBe(true);
  expect(worktreeRadio.disabled).toBe(false);

  click("Source");
  await dialog.findByText(child);
  expect(worktreeRadio.checked).toBe(true);
  click(t("projectChooseCurrentDirectory"));
  await waitFor(() => expect(writes.at(-1)).toEqual({
    method: "POST", path: resourcesPath, body: { kind: "local_directory", ref },
  }));
});

test("directory picker shows Baton Ship controls only in worktree mode and sends auto_pr and base_branch", async () => {
  const capable = { ...runtime, capabilities: { local_worktree: true } };
  const ref = { machine_id: capable.machine_id, path: child, mode: "worktree", auto_pr: true, base_branch: "main" };
  const { writes } = mountProject(<ProjectPage id={project.id} />, (path, method, body) => {
    if (path === "/api/runtimes") return Response.json({ runtimes: [capable] });
    if (path === browsePath(capable.id)) {
      if (JSON.stringify(body) === JSON.stringify({ path: child })) return directory(child, home, [], false, true);
      return directory(home, "", [child], false, false);
    }
    if (path === resourcesPath && method === "POST") {
      return Response.json({ ...repository, kind: "local_directory", label: "", ref }, { status: 201 });
    }
  });
  const dialog = await openPicker();
  await dialog.findByLabelText(t("projectMachine"));
  fill(t("projectMachine"), capable.id);
  await dialog.findByText(home);
  expect(dialog.queryByLabelText(t("projectBaseBranch"))).toBeNull();

  click("Source");
  await dialog.findByText(child);
  const shipCheckbox = dialog.getByRole("checkbox", { name: new RegExp("Baton Ship", "u") });
  act(() => { shipCheckbox.click(); });
  fill(t("projectBaseBranch"), "main");
  click(t("projectChooseCurrentDirectory"));
  await waitFor(() => expect(writes.at(-1)).toEqual({
    method: "POST",
    path: resourcesPath,
    body: { kind: "local_directory", ref },
  }));
});

test("directory picker supports docker_worktree mode with optional container image and Baton Ship", async () => {
  const dockerRuntime = { ...runtime, capabilities: { local_worktree: true, docker_sandbox: true } };
  const ref = {
    machine_id: dockerRuntime.machine_id,
    path: child,
    mode: "docker_worktree",
    docker_image: "node:22-bookworm",
    auto_pr: true,
    base_branch: "main",
  };
  const { writes } = mountProject(<ProjectPage id={project.id} />, (path, method) => {
    if (path === "/api/runtimes") return Response.json({ runtimes: [dockerRuntime] });
    if (path === browsePath(dockerRuntime.id)) return directory(child, home, [], false, true);
    if (path === resourcesPath && method === "POST") {
      return Response.json({ ...repository, kind: "local_directory", label: "", ref }, { status: 201 });
    }
  });
  const dialog = await openPicker();
  await dialog.findByLabelText(t("projectMachine"));
  fill(t("projectMachine"), dockerRuntime.id);
  await dialog.findByText(child);

  const dockerRadio = dialog.getByRole("radio", { name: new RegExp(t("projectDockerWorktree"), "u") });
  act(() => { dockerRadio.click(); });
  expect(dialog.queryByText(t("projectDockerSandboxUnsupportedHint"))).toBeNull();
  fill(t("projectDockerImage"), "  node:22-bookworm  ");
  act(() => { dialog.getByRole("checkbox", { name: new RegExp("Baton Ship", "u") }).click(); });
  fill(t("projectBaseBranch"), "main");
  click(t("projectChooseCurrentDirectory"));
  await waitFor(() => expect(writes.at(-1)).toEqual({
    method: "POST",
    path: resourcesPath,
    body: { kind: "local_directory", ref },
  }));
});

test("directory picker auto-selects the only online machine and hides dot-prefixed entries until toggled", async () => {
  mountProject(<ProjectPage id={project.id} />, path => {
    if (path === "/api/runtimes") return Response.json({ runtimes: [runtime] });
    if (path === browsePath()) return directory(home, "", [`${home}/.cache`, `${home}/.git`, child]);
  });
  const dialog = await openPicker();
  // Auto-browses the sole online machine without requiring a manual dropdown change.
  await dialog.findByText(home);
  expect(dialog.getByRole("button", { name: "Source" })).toBeTruthy();
  expect(dialog.queryByRole("button", { name: ".cache" })).toBeNull();
  expect(dialog.queryByRole("button", { name: ".git" })).toBeNull();

  const toggle = dialog.getByRole("checkbox", { name: t("projectDirectoryShowHidden", { count: 2 }) });
  act(() => { toggle.click(); });
  expect(dialog.getByRole("button", { name: ".cache" })).toBeTruthy();
  expect(dialog.getByRole("button", { name: ".git" })).toBeTruthy();
});

test("pressing Enter inside manual path input triggers browse automatically", async () => {
  const customTarget = "/Users/dev/custom-app";
  mountProject(<ProjectPage id={project.id} />, (path, _method, body) => {
    if (path === "/api/runtimes") return Response.json({ runtimes: [runtime] });
    if (path === browsePath()) {
      return JSON.stringify(body) === JSON.stringify({ path: customTarget })
        ? directory(customTarget, "/Users/dev")
        : directory(home, "", [child]);
    }
  });

  const dialog = await openPicker();
  await dialog.findByText(home);
  const manualInput = dialog.getByLabelText(t("projectDirectoryManualPath"));
  fireEvent.change(manualInput, { target: { value: customTarget } });
  expect(dialog.getByRole("button", { name: t("projectChooseCurrentDirectory") })).toHaveProperty("disabled", true);

  fireEvent.keyDown(manualInput, { key: "Enter" });
  expect(await dialog.findByText(customTarget)).toBeTruthy();
  await waitFor(() => expect(dialog.getByRole("button", { name: t("projectChooseCurrentDirectory") })).toHaveProperty("disabled", false));
});
