import { screen, waitFor, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { format, t } from "../i18n";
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

test("local directory resources are shown read-only", async () => {
  const directory = { ...repository, id: "directory", label: "Checkout", kind: "local_directory",
    ref: { machine_id: "host-1", path: "/src/atlas", mode: "worktree" } };
  mountProject(<ProjectPage id={project.id} />, path => path === resourcesPath ? Response.json({ resources: [directory] }) : undefined);
  for (const value of ["Checkout", "host-1", "/src/atlas", t("projectWorktree"), t("projectLocalDirectoryHint")]) {
    expect(await screen.findByText(value)).toBeTruthy();
  }
  expect(screen.getByRole("listitem").querySelector("button")).toBeNull();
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
  click(format(t("projectEditResource"), { name: "Source" }));
  fill(t("projectResourceLabel"), "Build");
  fill(t("projectGitRef"), "");
  click(t("save"));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  click(format(t("projectRemoveResource"), { name: "Build" }));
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
