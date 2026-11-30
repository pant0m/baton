import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { t } from "../i18n";
import { failure } from "../settings/settings-test-support";
import { click, expectFieldError, fill } from "../test-support";
import { ProjectPage } from "./project-page";
import { mountProject, project, repository, resourcesPath } from "./project-test-support";

test("adding a repository validates the url locally and shows 409 duplicate under the field", async () => {
  const { writes } = mountProject(<ProjectPage id={project.id} />, (path, method) =>
    path === resourcesPath && method === "POST" ? failure("duplicate_resource") : undefined);
  await screen.findByRole("button", { name: t("projectAddRepository") });
  click(t("projectAddRepository"));
  for (const url of ["", "https://example.test/with space", "git://example.test/repo"]) {
    fill(t("projectRepositoryUrl"), url);
    click(t("projectAdd"));
    expectFieldError(t("projectRepositoryUrl"), t("projectRepositoryUrlInvalid"));
    expect(writes).toEqual([]);
  }
  fill(t("projectRepositoryUrl"), "git@example.test:atlas");
  fill(t("projectGitRef"), "main");
  fill(t("projectResourceLabel"), "Source");
  click(t("projectAdd"));
  await screen.findByText(t("errorDuplicateResource"));
  expectFieldError(t("projectRepositoryUrl"), t("errorDuplicateResource"));
  expect(writes).toEqual([{ path: resourcesPath, method: "POST",
    body: { kind: "repository", label: "Source", ref: { url: "git@example.test:atlas", git_ref: "main" } } }]);
});

test.each(["online", "offline", "empty"])("local directories resolve machine names and allow mode switching with %s runtimes", async state => {
  const machineName = state === "empty" ? undefined : "Build station";
  const directory = { ...repository, id: "directory", label: "Checkout", kind: "local_directory",
    ref: { machine_id: "host-1", path: "/src/atlas", mode: "worktree" } };
  const time = "2026-11-27T00:00:00Z";
  mountProject(<ProjectPage id={project.id} />, path => {
    if (path === resourcesPath) return Response.json({ resources: [directory] });
    if (path === "/api/runtimes") return Response.json({ runtimes: machineName ? [{
      id: "runtime", workspace_id: "workspace", owner_user_id: "alice", machine_id: "host-1", machine_name: machineName,
      cli_kind: "pi", cli_version: "1.6.1", max_concurrency: 1, capabilities: { local_worktree: true }, boot_id: "boot", generation: 1,
      created_at: time, updated_at: time, last_heartbeat_at: time, online: state === "online",
    }] : [] });
  });
  for (const value of ["Checkout", machineName ?? "host-1", "/src/atlas"]) {
    expect(await screen.findByText(value)).toBeTruthy();
  }
  if (state === "online") expect(screen.queryByText(t("projectLocalDirectoryHint"))).toBeNull();
  else expect(await screen.findByText(t("projectLocalDirectoryHint"))).toBeTruthy();
  const modeSelect = screen.getByLabelText(`${t("projectDirectoryMode")} Checkout`) as HTMLSelectElement;
  expect(modeSelect.value).toBe("worktree");
  const removeButton = screen.getByRole("button", { name: t("projectRemoveResource", { name: "Checkout" }) });
  expect(removeButton.textContent).toBe(t("projectRemoveShort"));
  expect(screen.getByText("/src/atlas").className).toContain("wrap-anywhere");
});

test("unlabeled resources keep accessible full names on edit and remove buttons while showing concise text", async () => {
  const longPath = "/Users/alice/workspace/projects/very-long-directory-name-without-spaces/checkout";
  const longUrl = "https://github.com/example-organization/very-long-repository-name-without-label";
  const unlabeledRepo = { ...repository, id: "repo-long", label: "", ref: { url: longUrl, git_ref: "main" } };
  const unlabeledDir = {
    ...repository, id: "dir-long", position: 1, label: "", kind: "local_directory",
    ref: { machine_id: "host-1", path: longPath, mode: "in_place" },
  };
  mountProject(<ProjectPage id={project.id} />, path => {
    if (path === resourcesPath) return Response.json({ resources: [unlabeledRepo, unlabeledDir] });
    if (path === "/api/runtimes") return Response.json({ runtimes: [] });
  });
  const editRepo = await screen.findByRole("button", { name: t("projectEditResource", { name: longUrl }) });
  const removeRepo = screen.getByRole("button", { name: t("projectRemoveResource", { name: longUrl }) });
  const removeDir = screen.getByRole("button", { name: t("projectRemoveResource", { name: longPath }) });
  expect(editRepo.textContent).toBe(t("projectEditShort"));
  expect(removeRepo.textContent).toBe(t("projectRemoveShort"));
  expect(removeDir.textContent).toBe(t("projectRemoveShort"));
  expect(screen.getByText(longPath).className).toContain("wrap-anywhere");
  expect(screen.getByText("host-1").className).toContain("wrap-anywhere");
});

test("unknown resource kinds display their label or a fallback and remain read-only", async () => {
  const future = { ...repository, id: "future", label: "Artifact", kind: "artifact", ref: { path: "opaque" } };
  mountProject(<ProjectPage id={project.id} />, path => path === resourcesPath ?
    Response.json({ resources: [future, { ...future, id: "unlabelled", label: "" }] }) : undefined);
  await screen.findByText("Artifact");
  const rows = screen.getAllByRole("listitem");
  expect(rows.map(row => row.textContent)).toEqual(["Artifact", t("projectUnknownResource")]);
  expect(rows.every(row => !row.querySelector("button"))).toBe(true);
});

test("resources follow position and an unrecognized directory mode stays read-only", async () => {
  const directory = { ...repository, id: "directory", position: 0, kind: "local_directory", label: "Checkout",
    ref: { machine_id: "host-1", path: "/src/atlas", mode: "future-mode" } };
  mountProject(<ProjectPage id={project.id} />, path => path === resourcesPath ?
    Response.json({ resources: [repository, directory] }) : undefined);
  await screen.findByText(t("projectUnknownMode"));
  const [first, second] = screen.getAllByRole("listitem");
  expect(within(first!).getByText("Checkout")).toBeTruthy();
  expect(within(first!).queryByRole("button")).toBeNull();
  expect(within(second!).getByText(repository.label)).toBeTruthy();
});

test("a repository can be added, edited, and removed using the resource endpoints", async () => {
  let resources: (typeof repository)[] = [];
  const itemPath = `${resourcesPath}/repo`;
  const { writes } = mountProject(<ProjectPage id={project.id} />, (path, method) => {
    if (path === resourcesPath && method === "GET") return Response.json({ resources });
    if (path === resourcesPath && method === "POST") {
      resources = [repository];
      return Response.json(repository, { status: 201 });
    }
    if (path === itemPath && method === "PATCH") {
      const updated = { ...repository, label: "Build", ref: { ...repository.ref, git_ref: "" } };
      resources = [updated];
      return Response.json(updated);
    }
    if (path === itemPath && method === "DELETE") {
      resources = [];
      return new Response(null, { status: 204 });
    }
  }, "member");
  await screen.findByText(t("projectResourcesEmpty"));
  click(t("projectAddRepository"));
  fill(t("projectRepositoryUrl"), repository.ref.url);
  fill(t("projectGitRef"), "main");
  fill(t("projectResourceLabel"), "Source");
  click(t("projectAdd"));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(screen.getByText(repository.ref.url)).toBeTruthy();
  expect(screen.getByText("main")).toBeTruthy();
  click(t("projectEditResource", { name: "Source" }));
  fill(t("projectResourceLabel"), "Build");
  fill(t("projectGitRef"), "");
  click(t("save"));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  click(t("projectRemoveResource", { name: "Build" }));
  const dialog = screen.getByRole("dialog");
  expect(within(dialog).getByText(t("projectRemoveResourceWarning"))).toBeTruthy();
  click(t("projectConfirmRemoveResource"));
  await screen.findByText(t("projectResourcesEmpty"));
  expect(writes).toEqual([
    { path: resourcesPath, method: "POST", body: { label: "Source", kind: "repository", ref: {
      url: repository.ref.url, git_ref: "main",
    } } },
    { path: itemPath, method: "PATCH", body: { label: "Build", ref: { git_ref: "" } } },
    { path: itemPath, method: "DELETE", body: undefined },
  ]);
});

test("repository validation points to the server's field", async () => {
  const { writes } = mountProject(<ProjectPage id={project.id} />, (path, method) =>
    path === resourcesPath && method === "POST" ? failure("validation", 400, { field: "git_ref" }) : undefined);
  await screen.findByRole("button", { name: t("projectAddRepository") });
  click(t("projectAddRepository"));
  fill(t("projectRepositoryUrl"), "ssh://example.test/atlas");
  fill(t("projectGitRef"), "invalid ref");
  click(t("projectAdd"));
  await screen.findByText(t("errorValidation"));
  expectFieldError(t("projectGitRef"), t("errorValidation"));
  expect(writes).toEqual([{ path: resourcesPath, method: "POST",
    body: { kind: "repository", ref: { url: "ssh://example.test/atlas", git_ref: "invalid ref" } } }]);
});

test("adding a repository accepts an HTTP address", async () => {
  const url = "http://example.test/atlas";
  const { writes } = mountProject(<ProjectPage id={project.id} />, (path, method) =>
    path === resourcesPath && method === "POST"
      ? Response.json({ ...repository, ref: { url } }, { status: 201 }) : undefined);
  await screen.findByText(t("projectResourcesEmpty"));
  click(t("projectAddRepository"));
  fill(t("projectRepositoryUrl"), url);
  click(t("projectAdd"));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes).toEqual([{ path: resourcesPath, method: "POST", body: { kind: "repository", ref: { url } } }]);
});

test("local directories can switch between in_place and worktree, surface 422 errors, and be removed", async () => {
  const time = "2026-11-27T00:00:00Z";
  let directory = {
    ...repository, id: "directory", label: "Checkout", kind: "local_directory",
    ref: { machine_id: "host-1", path: "/src/atlas", mode: "in_place" },
  };
  let removed = false;
  let rejectWorktree = true;
  const { writes } = mountProject(<ProjectPage id={project.id} />, (path, method) => {
    if (path === resourcesPath && method === "GET") return Response.json({ resources: removed ? [] : [directory] });
    if (path === "/api/runtimes") return Response.json({ runtimes: [{
      id: "runtime", workspace_id: "workspace", owner_user_id: "alice", machine_id: "host-1", machine_name: "Build station",
      cli_kind: "pi", cli_version: "1.6.1", max_concurrency: 1, capabilities: { local_worktree: true }, boot_id: "boot", generation: 1,
      created_at: time, updated_at: time, last_heartbeat_at: time, online: true,
    }] });
    if (path === `${resourcesPath}/directory` && method === "PATCH") {
      if (rejectWorktree) return failure("runtime_worktree_unsupported", 422);
      directory = { ...directory, ref: { ...directory.ref, mode: "worktree" } };
      return Response.json(directory);
    }
    if (path === `${resourcesPath}/directory` && method === "DELETE") {
      removed = true;
      return new Response(null, { status: 204 });
    }
  });
  const modeSelect = await screen.findByLabelText(`${t("projectDirectoryMode")} Checkout`) as HTMLSelectElement;
  expect(modeSelect.value).toBe("in_place");

  fireEvent.change(modeSelect, { target: { value: "worktree" } });
  expect((await screen.findByRole("alert")).textContent).toBe(t("errorRuntimeWorktreeUnsupported"));

  rejectWorktree = false;
  fireEvent.change(modeSelect, { target: { value: "worktree" } });
  await waitFor(() => expect(modeSelect.value).toBe("worktree"));

  click(t("projectRemoveResource", { name: "Checkout" }));
  const dialog = screen.getByRole("dialog");
  expect(within(dialog).getByText(t("projectRemoveLocalDirectoryWarning"))).toBeTruthy();
  click(t("projectConfirmRemoveLocalDirectory"));
  await screen.findByText(t("projectResourcesEmpty"));
  expect(writes).toEqual([
    { path: `${resourcesPath}/directory`, method: "PATCH", body: { ref: { mode: "worktree" } } },
    { path: `${resourcesPath}/directory`, method: "PATCH", body: { ref: { mode: "worktree" } } },
    { path: `${resourcesPath}/directory`, method: "DELETE", body: undefined },
  ]);
});

test("Baton Ship auto_pr and base_branch can be configured on repositories and worktree local directories", async () => {
  const shipRepo = {
    ...repository,
    id: "repo-ship",
    label: "Main Repo",
    ref: { url: repository.ref.url, git_ref: "main", auto_pr: true, base_branch: "main" },
  };
  let worktreeDir = {
    ...repository,
    id: "dir-ship",
    position: 1,
    label: "Worktree Dir",
    kind: "local_directory",
    ref: { machine_id: "host-1", path: "/src/atlas", mode: "worktree", auto_pr: false, base_branch: "" },
  };
  let items = [shipRepo, worktreeDir];
  const { writes } = mountProject(<ProjectPage id={project.id} />, (path, method) => {
    if (path === resourcesPath && method === "GET") return Response.json({ resources: items });
    if (path === resourcesPath && method === "POST") {
      const created = {
        ...repository,
        id: "repo-created",
        label: "Shipped",
        ref: { url: "https://github.com/acme/ship", git_ref: "dev", auto_pr: true, base_branch: "develop" },
      };
      items = [...items, created];
      return Response.json(created, { status: 201 });
    }
    if (path === `${resourcesPath}/dir-ship` && method === "PATCH") {
      worktreeDir = {
        ...worktreeDir,
        ref: { ...worktreeDir.ref, auto_pr: true, base_branch: "release" },
      };
      items = items.map(item => item.id === worktreeDir.id ? worktreeDir : item);
      return Response.json(worktreeDir);
    }
  });

  await screen.findByText("Main Repo");
  expect(screen.getAllByText(t("projectBatonShipBadge"))).toHaveLength(1);
  expect(screen.getByText(t("projectBaseBranch"))).toBeTruthy();

  click(t("projectAddRepository"));
  fill(t("projectRepositoryUrl"), "https://github.com/acme/ship");
  fill(t("projectGitRef"), "dev");
  fill(t("projectResourceLabel"), "Shipped");
  fireEvent.click(screen.getByRole("checkbox", { name: new RegExp("Baton Ship", "u") }));
  fill(t("projectBaseBranch"), "  develop  ");
  click(t("projectAdd"));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());

  click(t("projectEditResource", { name: "Worktree Dir" }));
  const editDialog = within(screen.getByRole("dialog", { name: t("projectEditLocalDirectory") }));
  fireEvent.click(editDialog.getByRole("checkbox", { name: new RegExp("Baton Ship", "u") }));
  fireEvent.change(editDialog.getByLabelText(t("projectBaseBranch")), { target: { value: "release" } });
  fireEvent.click(editDialog.getByRole("button", { name: t("save") }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());

  expect(screen.getAllByText(t("projectBatonShipBadge"))).toHaveLength(3);
  expect(screen.getByText("release")).toBeTruthy();
  expect(writes).toEqual([
    {
      path: resourcesPath,
      method: "POST",
      body: {
        kind: "repository",
        label: "Shipped",
        ref: { url: "https://github.com/acme/ship", git_ref: "dev", auto_pr: true, base_branch: "develop" },
      },
    },
    {
      path: `${resourcesPath}/dir-ship`,
      method: "PATCH",
      body: { ref: { auto_pr: true, base_branch: "release" } },
    },
  ]);
});

test("docker_worktree local directories display and edit container image alongside Baton Ship", async () => {
  let dockerDir = {
    ...repository,
    id: "dir-docker",
    label: "Sandbox Dir",
    kind: "local_directory",
    ref: {
      machine_id: "host-1",
      path: "/src/sandbox",
      mode: "docker_worktree",
      docker_image: "ubuntu:24.04",
      auto_pr: true,
      base_branch: "main",
    },
  };
  const { writes } = mountProject(<ProjectPage id={project.id} />, (path, method) => {
    if (path === resourcesPath && method === "GET") return Response.json({ resources: [dockerDir] });
    if (path === `${resourcesPath}/dir-docker` && method === "PATCH") {
      dockerDir = {
        ...dockerDir,
        ref: { ...dockerDir.ref, docker_image: "golang:1.24-bookworm", base_branch: "develop" },
      };
      return Response.json(dockerDir);
    }
  });

  expect(await screen.findByText("Sandbox Dir")).toBeTruthy();
  expect(screen.getByText("ubuntu:24.04")).toBeTruthy();
  expect(screen.getByText(t("projectBatonShipBadge"))).toBeTruthy();

  click(t("projectEditResource", { name: "Sandbox Dir" }));
  const editDialog = within(screen.getByRole("dialog", { name: t("projectEditLocalDirectory") }));
  fireEvent.change(editDialog.getByLabelText(t("projectDockerImage")), { target: { value: "  golang:1.24-bookworm  " } });
  fireEvent.change(editDialog.getByLabelText(t("projectBaseBranch")), { target: { value: "develop" } });
  fireEvent.click(editDialog.getByRole("button", { name: t("save") }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());

  expect(await screen.findByText("golang:1.24-bookworm")).toBeTruthy();
  expect(writes).toEqual([
    {
      path: `${resourcesPath}/dir-docker`,
      method: "PATCH",
      body: { ref: { docker_image: "golang:1.24-bookworm", base_branch: "develop" } },
    },
  ]);
});

test("resources panel warns when docker_worktree runtime lacks dockerSandbox and edits PreComplete Verification checks", async () => {
  let dockerDir = {
    id: "dir-verify",
    project_id: project.id,
    kind: "local_directory",
    label: "Verify Dir",
    position: 0,
    ref: {
      machine_id: "machine-no-docker",
      path: "/Users/dev/verify",
      mode: "docker_worktree",
      docker_image: "node:22",
      auto_pr: false,
      base_branch: "",
    },
    verification_policy: null as unknown,
    created_by: "alice",
    created_at: "2026-11-27T00:00:00Z",
    updated_at: "2026-11-27T00:00:00Z",
  };
  const { writes } = mountProject(<ProjectPage id={project.id} />, (path, method, body) => {
    if (path === "/api/runtimes") {
      return Response.json({
        runtimes: [{
          id: "rt-no-docker",
          workspace_id: "one",
          owner_user_id: "alice",
          machine_id: "machine-no-docker",
          machine_name: "Laptop",
          cli_kind: "codex",
          cli_version: "1.0.0",
          max_concurrency: 1,
          capabilities: { local_worktree: true, docker_sandbox: false },
          boot_id: "b1",
          generation: 1,
          last_heartbeat_at: "2026-11-27T00:00:00Z",
          created_at: "2026-11-27T00:00:00Z",
          updated_at: "2026-11-27T00:00:00Z",
          online: true,
        }],
      });
    }
    if (path === resourcesPath && method === "GET") return Response.json({ resources: [dockerDir] });
    if (path === `${resourcesPath}/dir-verify` && method === "PATCH") {
      const patch = body as { verification_policy?: unknown };
      dockerDir = { ...dockerDir, verification_policy: patch.verification_policy ?? null };
      return Response.json(dockerDir);
    }
  });

  expect(await screen.findByText("Verify Dir")).toBeTruthy();
  expect(await screen.findByText(t("projectDockerSandboxUnsupportedHint"))).toBeTruthy();

  click(t("projectEditResource", { name: "Verify Dir" }));
  const editDialog = within(screen.getByRole("dialog", { name: t("projectEditLocalDirectory") }));
  expect(editDialog.getByText(t("projectDockerSandboxUnsupportedHint"))).toBeTruthy();

  // Open PreComplete Verification editor and add a check.
  fireEvent.click(editDialog.getByText(t("projectVerificationHeading")));
  fireEvent.click(editDialog.getByRole("button", { name: t("projectVerificationAddCheck") }));
  fireEvent.change(editDialog.getByLabelText(t("projectVerificationCheckName")), { target: { value: "unit-tests" } });
  fireEvent.change(editDialog.getByLabelText(t("projectVerificationCheckCommand")), { target: { value: "pnpm test" } });
  fireEvent.change(editDialog.getByLabelText(t("projectVerificationTimeout")), { target: { value: "180" } });
  fireEvent.change(editDialog.getByLabelText(t("projectVerificationMaxRepair")), { target: { value: "2" } });
  fireEvent.click(editDialog.getByRole("checkbox", { name: t("projectVerificationBlockOnFailure") }));

  fireEvent.click(editDialog.getByRole("button", { name: t("save") }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());

  expect(writes).toEqual([
    {
      path: `${resourcesPath}/dir-verify`,
      method: "PATCH",
      body: {
        verification_policy: {
          checks: [{ name: "unit-tests", command: "pnpm test", timeout_seconds: 180 }],
          max_repair_attempts: 2,
          block_on_failure: true,
        },
      },
    },
  ]);
  expect(await screen.findByText(t("projectVerificationChecksBadge", { count: 1 }))).toBeTruthy();
});
