import { AgentSchema, createApiClient, issueQueryOptions, type Member } from "@baton/core";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { useQuery } from "@tanstack/react-query";
import { expect, test, vi } from "vitest";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { WorkspaceGuard } from "../platform/workspace-guard";
import { AuthGuard } from "../shared/auth-guard";
import { activeAgent, me, setup, workspace } from "../test-support";
import { IssueCustomProperties } from "./issue-custom-properties";
import { failure, issue, mountIssues, switchLayout } from "./issue-test-support";
import { IssuesPage } from "./issues-page";

const date = "2026-12-05T00:00:00Z";
const property = (id: string, name: string, kind: string, extra: Record<string, unknown> = {}) => ({
  id, name, kind, description: "", options: [], position: 0, archived_at: null, created_at: date, updated_at: date, ...extra,
});
const properties = [
  property("severity", "Severity", "select", { options: ["Low", "High"], position: 0 }),
  property("tags", "Tags", "multi_select", { options: ["api", "ui"], position: 1 }),
  property("estimate", "Estimate", "number", { position: 2 }),
  property("blocked", "Blocked", "checkbox", { position: 3 }),
  property("spec", "Spec", "url", { position: 4 }),
  property("reviewer", "Reviewer", "actor", { position: 5 }),
  property("notes", "Notes", "text", { position: 6 }),
  property("legacy", "Legacy", "text", { archived_at: date, position: 7 }),
  property("unused", "Unused", "text", { archived_at: date, position: 8 }),
];
const members: Member[] = [{ userId: "alice", name: "Alice", email: "alice@example.test", role: "owner", avatar: "" }];
const agents = [AgentSchema.parse({ ...activeAgent, id: "bot", name: "Builder" })];

function mountSidebar(initial: Record<string, unknown>) {
  let values = { ...initial };
  const writes: { path: string; body: unknown }[] = [];
  const fetch = vi.fn<typeof globalThis.fetch>(async (input, init) => {
    const { pathname: path } = new URL(String(input));
    const method = init?.method ?? "GET";
    if (path === "/api/issue-properties") return Response.json({ issue_properties: properties });
    if (path === "/api/issues/id-1" && method === "GET") return Response.json(wireIssue());
    if (method === "PUT" && path.startsWith("/api/issues/id-1/properties/")) {
      const body = JSON.parse(String(init?.body)) as { value: unknown };
      writes.push({ path, body });
      const id = path.split("/").at(-1)!;
      if (body.value === "Broken") return failure("validation", 400);
      values = Object.fromEntries(Object.entries({ ...values, [id]: body.value }).filter(([, value]) => value !== null));
      return Response.json(wireIssue());
    }
    return failure("unexpected", 500);
  });
  function wireIssue() {
    return { ...issue(1), property_values: values, attachments: [], reactions: [], duplicates: [], labels: [] };
  }
  function Harness() {
    const query = useQuery(issueQueryOptions(useApi(), workspace.id, "id-1"));
    return query.data ? <IssueCustomProperties issue={query.data} members={members} agents={agents} /> : null;
  }
  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => workspace.id });
  setup(<AuthGuard><WorkspaceGuard slug={workspace.slug}><Harness /></WorkspaceGuard></AuthGuard>, { api, cachedMe: me });
  return { writes };
}

const group = () => screen.findByRole("group", { name: t("issueCustomProperties") });

test("the sidebar lists active properties and archived ones the issue still has a value for", async () => {
  const { writes } = mountSidebar({ severity: "Gone", tags: ["ui"], legacy: "Old note", reviewer: { type: "agent", id: "bot" } });
  const section = await group();
  for (const name of ["Severity", "Tags", "Estimate", "Blocked", "Spec", "Reviewer"]) {
    expect(within(section).getByText(name)).toBeTruthy();
  }
  expect(within(section).getByText(t("issuePropertyArchivedName", { name: "Legacy" }))).toBeTruthy();
  expect(within(section).queryByText(t("issuePropertyArchivedName", { name: "Unused" }))).toBeNull();
  expect(within(section).getByRole("button", { name: "Severity" }).getAttribute("aria-description"))
    .toBe(t("issuePropertyRemovedOption", { value: "Gone" }));
  expect(within(section).getByRole("button", { name: "Reviewer" }).getAttribute("aria-description")).toBe("Builder");

  fireEvent.click(within(section).getByRole("button", { name: t("issuePropertyClearNamed", { name: t("issuePropertyArchivedName", { name: "Legacy" }) }) }));
  await waitFor(() => expect(writes).toEqual([{ path: "/api/issues/id-1/properties/legacy", body: { value: null } }]));
  await waitFor(() => expect(within(section).queryByText(t("issuePropertyArchivedName", { name: "Legacy" }))).toBeNull());
});

test("pickers write the chosen option, toggle multi-select options and pick actors", async () => {
  const { writes } = mountSidebar({ tags: ["ui"] });
  const section = await group();
  fireEvent.click(within(section).getByRole("button", { name: "Severity" }));
  fireEvent.click(await screen.findByRole("menuitemradio", { name: "High" }));
  await waitFor(() => expect(writes.at(-1)).toEqual({ path: "/api/issues/id-1/properties/severity", body: { value: "High" } }));

  fireEvent.click(within(section).getByRole("button", { name: "Tags" }));
  fireEvent.click(await screen.findByRole("menuitemcheckbox", { name: "api" }));
  await waitFor(() => expect(writes.at(-1)).toEqual({ path: "/api/issues/id-1/properties/tags", body: { value: ["ui", "api"] } }));
  fireEvent.keyDown(document.activeElement ?? document.body, { key: "Escape" });

  fireEvent.click(within(section).getByRole("button", { name: "Reviewer" }));
  fireEvent.click(await screen.findByRole("menuitemradio", { name: /Alice/u }));
  await waitFor(() => expect(writes.at(-1)).toEqual({
    path: "/api/issues/id-1/properties/reviewer", body: { value: { type: "member", id: "alice" } },
  }));
});

test("text-like values save on Enter, restore on Escape, validate locally and clear when emptied", async () => {
  const { writes } = mountSidebar({ estimate: 2 });
  const section = await group();
  const estimate = within(section).getByLabelText<HTMLInputElement>("Estimate");
  expect(estimate.value).toBe("2");
  fireEvent.change(estimate, { target: { value: "3.5" } });
  fireEvent.keyDown(estimate, { key: "Enter" });
  await waitFor(() => expect(writes).toEqual([{ path: "/api/issues/id-1/properties/estimate", body: { value: 3.5 } }]));

  const spec = within(section).getByLabelText<HTMLInputElement>("Spec");
  fireEvent.change(spec, { target: { value: "docs/spec" } });
  fireEvent.keyDown(spec, { key: "Enter" });
  expect(await within(section).findByText(t("issuePropertyInvalidUrl"))).toBeTruthy();
  fireEvent.keyDown(spec, { key: "Escape" });
  expect(spec.value).toBe("");
  fireEvent.change(spec, { target: { value: "https://example.test/spec" } });
  fireEvent.blur(spec);
  await waitFor(() => expect(writes.at(-1)).toEqual({ path: "/api/issues/id-1/properties/spec", body: { value: "https://example.test/spec" } }));
  expect(await within(section).findByRole("link", { name: t("issuePropertyOpenLink", { name: "Spec" }) })).toBeTruthy();

  fireEvent.change(estimate, { target: { value: "" } });
  fireEvent.blur(estimate);
  await waitFor(() => expect(writes.at(-1)).toEqual({ path: "/api/issues/id-1/properties/estimate", body: { value: null } }));

  fireEvent.click(within(section).getByRole("checkbox", { name: "Blocked" }));
  await waitFor(() => expect(writes.at(-1)).toEqual({ path: "/api/issues/id-1/properties/blocked", body: { value: true } }));
});

test("a rejected value keeps the draft and shows the error", async () => {
  const { writes } = mountSidebar({});
  const section = await group();
  expect(within(section).getByRole("button", { name: "Severity" }).getAttribute("aria-description")).toBe(t("issuePropertyUnset"));
  const notes = within(section).getByLabelText<HTMLInputElement>("Notes");
  fireEvent.change(notes, { target: { value: "Broken" } });
  fireEvent.keyDown(notes, { key: "Enter" });
  expect(await within(section).findByText(t("errorValidation"))).toBeTruthy();
  expect(writes).toEqual([{ path: "/api/issues/id-1/properties/notes", body: { value: "Broken" } }]);
  expect(notes.value).toBe("Broken");
});

test("the table shows chosen properties as columns from the display popover", async () => {
  mountIssues(<IssuesPage />, {
    issues: [issue(1, "todo", { title: "Typed", property_values: { severity: "High", estimate: 3, blocked: false } })],
    respond: url => url.pathname === "/api/issue-properties" ? Response.json({ issue_properties: properties }) : undefined,
  });
  await screen.findByText("Typed");
  await switchLayout("issueTableView");
  fireEvent.click(screen.getByRole("button", { name: t("issueDisplayButton") }));
  const popover = await screen.findByRole("dialog", { name: t("issueDisplayButton") });
  const columns = await within(popover).findByRole("group", { name: t("issueDisplayPropertyColumns") });
  expect(within(columns).queryByRole("button", { name: "Legacy" })).toBeNull();
  for (const name of ["Severity", "Blocked"]) {
    const toggle = within(columns).getByRole("button", { name });
    expect(toggle.getAttribute("aria-pressed")).toBe("false");
    fireEvent.click(toggle);
    expect(toggle.getAttribute("aria-pressed")).toBe("true");
  }
  fireEvent.keyDown(popover, { key: "Escape" });
  const table = await screen.findByRole("table");
  expect(within(table).getByRole("columnheader", { name: "Severity" })).toBeTruthy();
  expect(within(table).getByRole("columnheader", { name: "Blocked" })).toBeTruthy();
  expect(within(table).queryByRole("columnheader", { name: "Estimate" })).toBeNull();
  expect(within(table).getByText("High")).toBeTruthy();
  expect(within(table).getByText(t("issuePropertyUnchecked"))).toBeTruthy();
});
