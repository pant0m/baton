import { authKeys, paths, workspaceKey } from "@baton/core";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import type { ReactNode } from "react";
import { expect, test, vi } from "vitest";
import { t } from "../i18n";
import { click, fill, me, workspace } from "../test-support";
import { GeneralSettingsPage } from "./general-settings-page";
import { ProfileSettingsPage, summarizeUserAgent } from "./profile-settings-page";
import { failure, mountSettings } from "./settings-test-support";

type Role = "owner" | "admin" | "member";
const other = { id: "two", name: "Beta Lab", slug: "beta-lab", issue_prefix: "BET", role: "member" };

function mountWith(page: ReactNode, role: Role = "owner") {
  let name: string = workspace.name;
  let agentIssueCompletion: "allowed" | "checked" | "reviewed" = "allowed";
  let userName = me.user.name;
  let aboutMe = me.user.aboutMe;
  const wireWorkspace = () => ({ id: workspace.id, name, slug: workspace.slug, issue_prefix: workspace.issuePrefix, role, agent_issue_completion: agentIssueCompletion });
  return mountSettings(page, (path, method, body) => {
    const input = (body ?? {}) as { name?: string; about_me?: string; agent_issue_completion?: "allowed" | "checked" | "reviewed" };
    if (path === "/api/workspace" && method === "PATCH") {
      if (input.name === "Taken") return failure("validation", 400, { field: "name" });
      name = input.name ?? name;
      agentIssueCompletion = input.agent_issue_completion ?? agentIssueCompletion;
      return Response.json(wireWorkspace());
    }
    if (path === "/api/me" && method === "PATCH") {
      userName = input.name ?? userName;
      aboutMe = input.about_me ?? aboutMe;
      return Response.json({ user: { id: me.user.id, email: me.user.email, name: userName, about_me: aboutMe } });
    }
    if (path === "/api/me") return Response.json({ user: { id: me.user.id, email: me.user.email, name: userName, about_me: aboutMe }, workspaces: [wireWorkspace(), other] });
    if (path === "/api/sessions" && method === "GET") return Response.json({ sessions: [] });
    return failure("not_found", 404);
  }, role);
}

test("owners render general settings without duplicate React keys", async () => {
  const errorSpy = vi.spyOn(console, "error").mockImplementation(() => undefined);
  try {
    mountWith(<GeneralSettingsPage />, "owner");
    expect(await screen.findByRole("heading", { level: 1, name: t("settingsGeneral") })).toBeTruthy();
    expect(screen.getByRole("button", { name: t("generalDeleteTitle") })).toBeTruthy();
    expect(errorSpy).not.toHaveBeenCalled();
  } finally {
    errorSpy.mockRestore();
  }
});

test("owners rename the workspace and see a saved confirmation and the fixed identity", async () => {
  const { writes, client } = mountWith(<GeneralSettingsPage />);
  expect(await screen.findByRole("heading", { level: 1, name: t("settingsGeneral") })).toBeTruthy();
  const input = screen.getByLabelText(t("workspaceName"), { exact: true });
  expect(input).toHaveProperty("value", workspace.name);
  const save = screen.getByRole("button", { name: t("save") });
  expect(save).toHaveProperty("disabled", true);
  expect(screen.getByText(`/${workspace.slug}`)).toBeTruthy();
  expect(screen.getByText(workspace.issuePrefix)).toBeTruthy();
  expect(screen.getByText(t("roleOwner"))).toBeTruthy();

  fill(t("workspaceName"), "   ");
  fireEvent.click(save);
  expect(await screen.findByText(t("generalNameRequired"))).toBeTruthy();
  expect(writes).toEqual([]);

  fill(t("workspaceName"), "  Acme Labs  ");
  fireEvent.click(screen.getByRole("button", { name: t("save") }));
  await waitFor(() => expect(writes).toEqual([{ path: "/api/workspace", method: "PATCH", body: { name: "Acme Labs" } }]));
  expect(await screen.findByRole("status")).toHaveProperty("textContent", t("saved"));
  await waitFor(() => expect(screen.getByLabelText(t("workspaceName"), { exact: true })).toHaveProperty("value", "Acme Labs"));
  const cached = client.getQueryData<typeof me>(["me"]);
  expect(cached?.workspaces.find(item => item.id === workspace.id)?.name).toBe("Acme Labs");

  fill(t("workspaceName"), "Taken");
  expect(screen.getByRole("status").textContent).toBe("");
  click(t("save"));
  expect(await screen.findByText(t("errorNameUnavailable"))).toBeTruthy();
});

test("members see workspace details read-only with an admin-only hint", async () => {
  const { writes } = mountWith(<GeneralSettingsPage />, "member");
  expect(await screen.findByText(t("generalAdminOnly"))).toBeTruthy();
  expect(screen.getByText(t("generalAgentCompletionAdminOnly"))).toBeTruthy();
  expect(screen.getByLabelText(t("workspaceName"), { exact: true })).toHaveProperty("disabled", true);
  expect(screen.getByLabelText(t("generalAgentCompletionTitle"), { exact: true })).toHaveProperty("disabled", true);
  expect(screen.getByRole("button", { name: t("save") })).toHaveProperty("disabled", true);
  expect(screen.getByText(t("roleMember"))).toBeTruthy();
  expect(writes).toEqual([]);
});

test.each(["owner", "admin"] as const)("%s updates the workspace agent issue completion rule", async role => {
  const { writes, client } = mountWith(<GeneralSettingsPage />, role);
  const select = await screen.findByLabelText(t("generalAgentCompletionTitle"), { exact: true });
  expect(screen.queryByText(t("generalAgentCompletionAdminOnly"))).toBeNull();
  expect(select).toHaveProperty("value", "allowed");

  fireEvent.change(select, { target: { value: "checked" } });
  await waitFor(() => expect(writes).toEqual([
    { path: "/api/workspace", method: "PATCH", body: { agent_issue_completion: "checked" } },
  ]));
  await waitFor(() => expect(client.getQueryData<typeof me>(["me"])?.workspaces[0]?.agentIssueCompletion).toBe("checked"));

  fireEvent.change(select, { target: { value: "reviewed" } });
  await waitFor(() => expect(writes).toEqual([
    { path: "/api/workspace", method: "PATCH", body: { agent_issue_completion: "checked" } },
    { path: "/api/workspace", method: "PATCH", body: { agent_issue_completion: "reviewed" } },
  ]));
});

test.each(["admin", "member"] as const)("%s cannot see workspace deletion controls", async role => {
  mountWith(<GeneralSettingsPage />, role);
  await screen.findByRole("heading", { name: t("settingsGeneral") });
  expect(screen.queryByRole("button", { name: t("generalDeleteTitle") })).toBeNull();
});

test.each([
  { remaining: [other], next: paths.workspace(other.slug), last: other.slug },
  { remaining: [], next: paths.onboarding(), last: null },
])("workspace deletion waits for confirmation and navigates to $next", async ({ remaining, next, last }) => {
  let resolveDelete!: (response: Response) => void;
  const pending = new Promise<Response>(resolve => { resolveDelete = resolve; });
  let deleted = false;
  const { client, navigation, store, writes } = mountSettings(<GeneralSettingsPage />, (path, method) => {
    if (path === "/api/workspace" && method === "DELETE") return pending;
    if (path === "/api/me") return Response.json({ ...me, workspaces: deleted ? remaining : [
      { ...workspace, issue_prefix: workspace.issuePrefix }, ...remaining,
    ] });
    return failure("not_found", 404);
  });
  client.setQueryData(authKeys.me, { ...me, workspaces: [
    workspace, ...remaining.map(item => ({ ...item, issuePrefix: item.issue_prefix, agentIssueCompletion: "allowed" as const })),
  ] });
  const key = [...workspaceKey(workspace.id), "cache"];
  const otherKey = [...workspaceKey(other.id), "cache"];
  client.setQueryData(key, "previous workspace data");
  client.setQueryData(otherKey, "other workspace data");

  fireEvent.click(await screen.findByRole("button", { name: t("generalDeleteTitle") }));
  const dialog = within(screen.getByRole("dialog", { name: t("generalDeleteTitle") }));
  const submit = dialog.getByRole("button", { name: t("generalDeleteConfirm") });
  const label = t("generalDeleteConfirmSlug", { slug: workspace.slug });
  expect(submit).toHaveProperty("disabled", true);
  fill(label, `/${workspace.slug}`);
  expect(submit).toHaveProperty("disabled", true);
  fill(label, workspace.slug);
  expect(submit).toHaveProperty("disabled", false);
  fireEvent.click(submit);
  await waitFor(() => expect(writes).toEqual([{ path: "/api/workspace", method: "DELETE", body: { confirm_slug: workspace.slug } }]));
  expect(navigation.replace).not.toHaveBeenCalled();
  expect(store.getState().slug).toBe(workspace.slug);
  expect(client.getQueryData(key)).toBe("previous workspace data");

  deleted = true;
  resolveDelete(Response.json({ deleted: true }));
  await waitFor(() => expect(navigation.replace).toHaveBeenCalledWith(next));
  expect(store.getState().slug).toBe(last);
  expect(client.getQueryData(key)).toBeUndefined();
  expect(client.getQueryData(otherKey)).toBe("other workspace data");
});

test("a rejected deletion leaves the workspace selected and the dialog available", async () => {
  const { client, navigation, store } = mountSettings(<GeneralSettingsPage />, () => failure("forbidden", 403));
  fireEvent.click(await screen.findByRole("button", { name: t("generalDeleteTitle") }));
  const dialog = within(screen.getByRole("dialog", { name: t("generalDeleteTitle") }));
  fill(t("generalDeleteConfirmSlug", { slug: workspace.slug }), workspace.slug);
  fireEvent.click(dialog.getByRole("button", { name: t("generalDeleteConfirm") }));
  expect(await dialog.findByRole("alert")).toBeTruthy();
  expect(navigation.replace).not.toHaveBeenCalled();
  expect(client.getQueryData<typeof me>(authKeys.me)?.workspaces[0]?.id).toBe(workspace.id);
  expect(store.getState().slug).toBe(workspace.slug);
});

test("profile updates the display name and lists every joined workspace with its role", async () => {
  const { writes, client } = mountWith(<ProfileSettingsPage />);
  client.setQueryData(["me"], { ...me, workspaces: [{ ...workspace }, { ...other, issuePrefix: other.issue_prefix, role: "member", agentIssueCompletion: "allowed" }] });
  expect(await screen.findByRole("heading", { level: 1, name: t("settingsProfile") })).toBeTruthy();
  expect(screen.getByLabelText(t("profileEmail"), { exact: true })).toHaveProperty("value", me.user.email);

  const workspaces = await screen.findByRole("list", { name: t("profileWorkspaces") });
  const rows = within(workspaces).getAllByRole("listitem");
  expect(rows).toHaveLength(2);
  expect(within(rows[0]!).getByText(t("profileCurrentWorkspace"))).toBeTruthy();
  expect(within(rows[0]!).getByText(t("roleOwner"))).toBeTruthy();
  expect(within(rows[1]!).getByText(t("roleMember"))).toBeTruthy();
  expect(within(rows[1]!).getByRole("link", { name: t("profileOpenWorkspace", { name: "Beta Lab" }) })
    .getAttribute("href")).toBe("/beta-lab/issues");

  const save = screen.getByRole("button", { name: t("save") });
  expect(save).toHaveProperty("disabled", true);
  fill(t("profileDisplayName"), "  Alice Chen ");
  click(t("save"));
  await waitFor(() => expect(writes).toEqual([{ path: "/api/me", method: "PATCH", body: { name: "Alice Chen" } }]));
  expect(await screen.findByText(t("saved"))).toBeTruthy();
  await waitFor(() => expect(screen.getByLabelText(t("profileDisplayName"), { exact: true })).toHaveProperty("value", "Alice Chen"));

  fill(t("profileAboutMe"), "Prefer Go + TypeScript; never auto git push.");
  click(t("save"));
  await waitFor(() => expect(writes).toEqual([
    { path: "/api/me", method: "PATCH", body: { name: "Alice Chen" } },
    { path: "/api/me", method: "PATCH", body: { about_me: "Prefer Go + TypeScript; never auto git push." } },
  ]));
  await waitFor(() => expect(screen.getByLabelText(t("profileAboutMe"), { exact: true }))
    .toHaveProperty("value", "Prefer Go + TypeScript; never auto git push."));
});

test.each([
  ["(Macintosh; Intel Mac OS X) HeadlessChrome/159.0 Safari/537.36", "Chrome · macOS"],
  ["(X11; Linux x86_64) Chromium/159.0 Safari/537.36", "Chromium · Linux"],
  ["(iPhone; CPU iPhone OS like Mac OS X) CriOS/159.0 Mobile Safari/604.1", "Chrome · iOS"],
  ["(Windows NT 10.0) Chrome/159.0 Safari/537.36 Edg/159.0", "Edge · Windows"],
  ["(Linux; Android) Chrome/159.0 Mobile Safari/537.36 EdgA/159.0", "Edge · Android"],
  ["(iPad) Version/18.1 Mobile Safari/604.1 EdgiOS/159.0", "Edge · iOS"],
  ["(Windows NT 10.0) Chrome/159.0 Safari/537.36 OPR/115.0", "Opera · Windows"],
  ["(iPhone) OPiOS/3.0 Mobile Safari/604.1", "Opera · iOS"],
  ["(iPhone) FxiOS/132.0 Mobile Safari/604.1", "Firefox · iOS"],
  ["(Macintosh; Intel Mac OS X) Version/18.1 Safari/605.1.15", "Safari · macOS"],
])("summarizes a session user agent %s as %s", (tokens, expected) => {
  expect(summarizeUserAgent(`Mozilla/5.0 ${tokens}`)).toBe(expected);
});

test("profile displays active device sessions, revokes one device, and revokes all other devices", async () => {
  const time = "2026-11-30T01:00:00Z";
  let sessions = [
    {
      id: "sess-current",
      auth_method: "github",
      user_agent: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) Chrome/131.0.0.0 Safari/537.36",
      ip_address: "192.0.2.10",
      created_at: time,
      last_seen_at: time,
      expires_at: time,
      current: true,
    },
    {
      id: "sess-mobile",
      auth_method: "oidc",
      user_agent: "Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) Version/18.1 Safari/604.1",
      ip_address: "198.51.100.22",
      created_at: time,
      last_seen_at: time,
      expires_at: time,
      current: false,
    },
    {
      id: "sess-linux",
      auth_method: "email",
      user_agent: "Mozilla/5.0 (X11; Linux x86_64; rv:132.0) Gecko/20100101 Firefox/132.0",
      ip_address: "203.0.113.5",
      created_at: time,
      last_seen_at: time,
      expires_at: time,
      current: false,
    },
  ];

  const { writes } = mountSettings(<ProfileSettingsPage />, (path, method) => {
    if (path === "/api/me") return Response.json(me);
    if (path === "/api/sessions" && method === "GET") return Response.json({ sessions });
    if (path === "/api/sessions/sess-mobile" && method === "DELETE") {
      sessions = sessions.filter(item => item.id !== "sess-mobile");
      return new Response(null, { status: 204 });
    }
    if (path === "/api/sessions/revoke-others" && method === "POST") {
      const count = sessions.filter(item => !item.current).length;
      sessions = sessions.filter(item => item.current);
      return Response.json({ revoked: count });
    }
    return failure("not_found", 404);
  });

  const list = await screen.findByRole("list", { name: t("profileSessions") });
  const items = within(list).getAllByRole("listitem");
  expect(items).toHaveLength(3);

  expect(within(items[0]!).getByText("Chrome · macOS")).toBeTruthy();
  expect(within(items[0]!).getByText(t("sessionCurrent"))).toBeTruthy();
  expect(within(items[0]!).getByText(t("sessionAuthGitHub"))).toBeTruthy();
  expect(within(items[0]!).queryByRole("button", { name: t("sessionRevoke") })).toBeNull();

  expect(within(items[1]!).getByText("Safari · iOS")).toBeTruthy();
  expect(within(items[1]!).getByText(t("sessionAuthOidc"))).toBeTruthy();
  expect(within(items[1]!).getByText("198.51.100.22")).toBeTruthy();

  fireEvent.click(within(items[1]!).getByRole("button", { name: t("sessionRevoke") }));
  await waitFor(() => expect(within(list).getAllByRole("listitem")).toHaveLength(2));

  click(t("sessionRevokeOthers"));
  await waitFor(() => expect(within(list).getAllByRole("listitem")).toHaveLength(1));
  expect(await screen.findByText(t("sessionRevokedCount", { count: 1 }))).toBeTruthy();
  expect(screen.queryByRole("button", { name: t("sessionRevokeOthers") })).toBeNull();
  expect(writes).toEqual([
    { path: "/api/sessions/sess-mobile", method: "DELETE", body: undefined },
    { path: "/api/sessions/revoke-others", method: "POST", body: undefined },
  ]);
});
