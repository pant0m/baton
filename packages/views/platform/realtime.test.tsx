import { ApiError, createApiClient, createMemoryStorage, paths, workKeys, type RealtimeSocketOptions, type RealtimeWebSocket } from "@baton/core";
import { act, fireEvent, screen, waitFor } from "@testing-library/react";
import { StrictMode, useState, type ReactNode } from "react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { t } from "../i18n";
import { issue } from "../issues/issue-test-support";
import { IssueViewProvider } from "../shared/issue-view-provider";
import { IssuePage } from "../issues/issue-page";
import { IssueBoard } from "../issues/issues-page";
import { AppShell } from "../layout/app-shell";
import { AuthGuard } from "../shared/auth-guard";
import { WorkspaceGuard } from "./workspace-guard";
import { click, me, setup, workspace } from "../test-support";
import { ProjectPage } from "../projects/project-page";
import { project, projectPath, resourcesPath } from "../projects/project-test-support";
import { PersonalRealtimeProvider, RealtimeProvider } from "./realtime";
import { OnboardingPage } from "../onboarding/onboarding-page";

const providerCallbacks: RealtimeSocketOptions["onEvent"][] = [];
vi.mock("@baton/core", async importOriginal => {
  const core = await importOriginal<typeof import("@baton/core")>();
  return {
    ...core,
    createRealtimeSocket: (options: RealtimeSocketOptions) => {
      providerCallbacks.push(options.onEvent);
      return core.createRealtimeSocket(options);
    },
  };
});

const first = { ...workspace, id: "b0804dbc-8487-4c2c-9819-239c07ea6fb0" };
const second = { ...first, id: "99404cc2-b9d7-40d7-92c5-e9bc806ff786", slug: "second" };
const actor = { type: "member", id: "bob" };
const getUrl = (id: string) => `wss://baton.test/api/realtime?workspace_id=${id}`;
const task = issue(7);
const frame = (workspaceId: string, type: string, payload: object) => new MessageEvent("message", {
  data: JSON.stringify({ type, workspace_id: workspaceId, actor, payload }),
});

class FakeSocket implements RealtimeWebSocket {
  static active = new Set<FakeSocket>();
  static peak = 0;
  static instances: FakeSocket[] = [];
  onopen: RealtimeWebSocket["onopen"] = null;
  onclose: RealtimeWebSocket["onclose"] = null;
  onerror: RealtimeWebSocket["onerror"] = null;
  onmessage: RealtimeWebSocket["onmessage"] = null;
  constructor(readonly url: string) {
    FakeSocket.instances.push(this);
    FakeSocket.active.add(this);
    FakeSocket.peak = Math.max(FakeSocket.peak, FakeSocket.active.size);
  }
  open() { this.onopen?.(new Event("open")); }
  disconnect(code = 1006) {
    FakeSocket.active.delete(this);
    this.onclose?.(new CloseEvent("close", { code }));
  }
  close = vi.fn(() => { FakeSocket.active.delete(this); });
}

function socket() {
  expect(FakeSocket.active.size).toBe(1);
  return [...FakeSocket.active][0]!;
}

function LiveShell({ children }: { children: ReactNode }) {
  return <RealtimeProvider getUrl={getUrl} WebSocketImpl={FakeSocket}><AppShell>{children}</AppShell></RealtimeProvider>;
}

const cachedMe = { ...me, workspaces: [first, second] };

test.each(["onboarding", "switcher"] as const)("a recipient can respond to a live invitation in the %s", async surface => {
  const session = { ...me, workspaces: surface === "onboarding" ? [] : [first] };
  const invite = {
    id: "invitation", workspaceId: second.id, workspaceSlug: "invited-team", workspaceName: "Invited Team",
    role: "admin", inviterName: "Alex", email: me.user.email, projectCount: 0,
    expiresAt: "2099-12-10T00:00:00Z", createdAt: "2026-12-01T00:00:00Z",
  };
  const listPersonalInvites = vi.fn().mockResolvedValue([]);
  const declinePersonalInvite = vi.fn().mockImplementation(async () => { listPersonalInvites.mockResolvedValue([]); });
  const acceptPersonalInvite = vi.fn().mockResolvedValue({ ...second, slug: invite.workspaceSlug, role: "admin" });
  const { navigation } = setup(<AuthGuard>{surface === "onboarding" ? (
    <PersonalRealtimeProvider getUrl={() => "wss://baton.test/api/realtime?scope=personal"} WebSocketImpl={FakeSocket}>
      <OnboardingPage />
    </PersonalRealtimeProvider>
  ) : (
    <WorkspaceGuard slug={first.slug}><LiveShell>Content</LiveShell></WorkspaceGuard>
  )}</AuthGuard>, {
    cachedMe: session,
    api: { getMe: vi.fn().mockResolvedValue(session), listPersonalInvites, acceptPersonalInvite, declinePersonalInvite },
  });
  await waitFor(() => expect(listPersonalInvites).toHaveBeenCalled());
  await act(async () => socket().open());
  expect(screen.queryByText(invite.workspaceName)).toBeNull();
  listPersonalInvites.mockResolvedValue([invite]);
  act(() => socket().onmessage?.(frame(second.id, "personal_invites:changed", {})));
  if (surface === "onboarding") {
    await screen.findByText(invite.workspaceName);
    fireEvent.click(screen.getByRole("button", { name: t("inviteAccept") }));
    await waitFor(() => expect(navigation.replace).toHaveBeenCalledWith(paths.issues(invite.workspaceSlug)));
    expect(acceptPersonalInvite).toHaveBeenCalledWith(invite.id);
  } else {
    const trigger = screen.getByRole("button", { name: t("workspaceSwitchMenu") });
    await waitFor(() => expect(trigger.textContent).toContain("1"));
    fireEvent.click(trigger);
    fireEvent.click(await screen.findByText(invite.workspaceName));
    fireEvent.click(screen.getByRole("menuitem", { name: t("inviteDecline") }));
    await waitFor(() => expect(declinePersonalInvite).toHaveBeenCalledWith(invite.id));
    await waitFor(() => expect(trigger.textContent).not.toContain("1"));
    expect(navigation.replace).not.toHaveBeenCalledWith(paths.issues(invite.workspaceSlug));
  }
});

function mountRealtime(children: ReactNode = "Content", getMe = vi.fn().mockResolvedValue(cachedMe)) {
  function SwitchableWorkspace() {
    const [slug, setSlug] = useState<string>(first.slug);
    const [renderCount, setRenderCount] = useState(0);
    return <>
      <button onClick={() => setSlug(second.slug)}>Switch workspace</button>
      <button onClick={() => setRenderCount(count => count + 1)}>Render {renderCount}</button>
      <AuthGuard><WorkspaceGuard slug={slug}>
        <RealtimeProvider getUrl={id => getUrl(id)} WebSocketImpl={FakeSocket}>
          <AppShell>{children}</AppShell>
        </RealtimeProvider>
      </WorkspaceGuard></AuthGuard>
    </>;
  }
  const listPins = vi.fn().mockResolvedValue({ pins: [] });
  // StrictMode mounts twice. The read started by the discarded mount is aborted through its query signal and
  // replaced, so only reads whose signal was not aborted count as (re)syncs.
  const pinReads = () => listPins.mock.calls.filter(([scope]) => !scope?.signal?.aborted).length;
  return { listPins, pinReads, ...setup(<StrictMode><SwitchableWorkspace /></StrictMode>, {
    cachedMe, api: { listPins, getMe },
  }) };
}

function mountLiveIssue(children: ReactNode, options: {
  issues?: (typeof task)[];
  respond: (url: URL, method: string) => Response | undefined;
}) {
  const statuses = ["todo", "done"].map((key, position) => ({
    key, position, name: key, color: "#123456", is_builtin: true, category: key === "done" ? "done" : "unstarted",
  }));
  const workflow = {
    id: "default", name: "Default", description: "", is_default: true, created_by: null,
    created_at: task.created_at, updated_at: task.updated_at,
    steps: statuses.map(({ key, position }) => ({
      status_key: key, position, handler: { type: "none", id: null }, instructions: "",
      next_status_key: null, back_status_key: null, effective_next_status_key: null,
    })),
  };
  const reads: URL[] = [];
  const api = createApiClient({ baseUrl: "https://baton.test", fetch: async (input, init) => {
    const url = new URL(String(input));
    const method = init?.method ?? "GET";
    if (method === "GET") reads.push(url);
    const response = options.respond(url, method);
    if (response) return response;
    if (url.pathname === "/api/statuses") return Response.json({ statuses });
    if (url.pathname === "/api/workflows") return Response.json({ workflows: [workflow] });
    if (url.pathname === "/api/projects") return Response.json({ projects: [] });
    if (url.pathname === "/api/members") return Response.json({ members: [] });
    if (url.pathname === "/api/issues") return Response.json({
      issues: (options.issues ?? []).filter(item => !url.searchParams.has("status_key") ||
        url.searchParams.getAll("status_key").includes(item.status_key)),
      next_cursor: null,
    });
    if (url.pathname === `/api/issues/${task.identifier}`) return Response.json({ ...task, attachments: [] });
    throw new Error(`Unexpected API request: ${method} ${url.pathname}`);
  } });
  return { reads, ...setup(<IssueViewProvider storage={createMemoryStorage()}>
    <AuthGuard><WorkspaceGuard slug={first.slug}><LiveShell>{children}</LiveShell></WorkspaceGuard></AuthGuard>
  </IssueViewProvider>, { cachedMe: { ...me, workspaces: [first] }, api }) };
}

beforeEach(() => {
  FakeSocket.active.clear();
  FakeSocket.peak = 0;
  FakeSocket.instances = [];
  providerCallbacks.length = 0;
});
afterEach(() => {
  vi.useRealTimers();
});

test("an issue:updated frame moves a card on the existing board", async () => {
  const issues = [task];
  const { reads, navigation } = mountLiveIssue(<IssueBoard />, {
    issues,
    respond: ({ pathname }, method) => {
      if (pathname === "/api/pins" && method === "GET") return Response.json({ pins: [] });
    },
  });
  const card = () => screen.getByRole("link", { name: task.title });
  expect((await screen.findByRole("link", { name: task.title })).closest("[data-issue-column]")?.getAttribute("data-issue-column")).toBe("todo");
  const readsBeforeEvent = reads.length;
  const updated = { ...task, status_key: "done", revision: 2 };
  issues[0] = updated;
  act(() => {
    socket().open();
    socket().onmessage?.(frame(first.id, "issue:updated", { ...updated, attachments: [] }));
  });
  await waitFor(() => expect(card().closest("[data-issue-column]")?.getAttribute("data-issue-column")).toBe("done"));
  expect(reads.slice(readsBeforeEvent).some(url => url.pathname === "/api/issues")).toBe(true);
  expect(navigation.replace).not.toHaveBeenCalled();
});

test("a comment:created frame refetches the open issue thread and shows the reply", async () => {
  const original = {
    id: "first-comment", issue_id: task.id, root_id: null, reply_to_id: null, author: actor, body: "Original thread",
    is_note: false, revision: 1, deleted: false, mentions: [], attachments: [],
    created_at: task.created_at, updated_at: task.updated_at,
  };
  const reply = { ...original, id: "second-comment", root_id: original.id, reply_to_id: original.id,
    body: "Reply from another client" };
  let hasReply = false;
  const { reads } = mountLiveIssue(<IssuePage issue={task.identifier} />, {
    issues: [task],
    respond: ({ pathname }, method) => {
      if (method !== "GET") return;
      if (pathname === "/api/pins") return Response.json({ pins: [] });
      if (pathname === `/api/issues/${task.id}/comments`) return Response.json({ comments: hasReply ? [original, reply] : [original] });
      if (pathname === `/api/issues/${task.id}/activities`) return Response.json({ activities: [] });
      if (pathname === `/api/issues/${task.id}/attachments`) return Response.json({ attachments: [] });
      if (pathname === `/api/issues/${task.id}/children`) return Response.json({ issues: [] });
    },
  });
  await screen.findByText(original.body);
  hasReply = true;
  act(() => {
    socket().open();
    socket().onmessage?.(frame(first.id, "comment:created", reply));
  });
  await screen.findByText(reply.body);
  expect(reads.filter(url => url.pathname.endsWith("/comments"))).toHaveLength(2);
});

test("the overlay waits two seconds after disconnect and clears on reconnect with a resync", async () => {
  const { pinReads } = mountRealtime(<input aria-label="Draft" />);
  const draft = await screen.findByRole("textbox", { name: "Draft" });
  await waitFor(() => expect(pinReads()).toBe(1));
  draft.focus();
  vi.useFakeTimers();
  expect(screen.queryByText(t("realtimeDisconnected"))).toBeNull();
  act(() => socket().open());
  expect(screen.queryByText(t("realtimeDisconnected"))).toBeNull();
  act(() => socket().disconnect());
  act(() => vi.advanceTimersByTime(1_999));
  expect(screen.queryByText(t("realtimeDisconnected"))).toBeNull();
  act(() => vi.advanceTimersByTime(1));
  const banner = screen.getByText(t("realtimeDisconnected"));
  const liveRegion = banner.closest('[aria-live="polite"]');
  expect(liveRegion?.closest("main")?.classList.contains("relative")).toBe(true);
  expect(liveRegion?.classList.contains("absolute")).toBe(true);
  expect(document.activeElement).toBe(draft);
  expect(screen.getByText(t("realtimeDisconnected"))).toBeTruthy();
  await act(async () => socket().open());
  expect(screen.queryByText(t("realtimeDisconnected"))).toBeNull();
  expect(pinReads()).toBe(2);
});

test.each(["clean", "failed attempt", "deadline"])("first open resync behavior after %s", async firstAttempt => {
  vi.useFakeTimers();
  const { listPins, pinReads } = mountRealtime();
  await act(async () => vi.advanceTimersByTimeAsync(0));
  expect(pinReads()).toBe(1);
  expect(listPins.mock.calls.every(([scope]) => scope?.workspaceId === first.id)).toBe(true);
  if (firstAttempt === "failed attempt") {
    act(() => socket().disconnect());
    act(() => vi.advanceTimersByTime(9_999));
    expect(screen.queryByText(t("realtimeDisconnected"))).toBeNull();
    act(() => vi.advanceTimersByTime(1));
    expect(screen.getByText(t("realtimeDisconnected"))).toBeTruthy();
  }
  if (firstAttempt === "deadline") {
    act(() => vi.advanceTimersByTime(9_999));
    expect(screen.queryByText(t("realtimeDisconnected"))).toBeNull();
    act(() => vi.advanceTimersByTime(1));
    expect(screen.getByText(t("realtimeDisconnected"))).toBeTruthy();
  }
  await act(async () => socket().open());
  expect(screen.queryByText(t("realtimeDisconnected"))).toBeNull();
  expect(pinReads()).toBe(firstAttempt === "clean" ? 1 : 2);
});

test("a brief disconnect recovers without showing the overlay", async () => {
  vi.useFakeTimers();
  mountRealtime();
  act(() => socket().open());
  act(() => socket().disconnect());
  act(() => vi.advanceTimersByTime(1_200));
  await act(async () => socket().open());
  act(() => vi.advanceTimersByTime(800));
  expect(screen.queryByText(t("realtimeDisconnected"))).toBeNull();
});

test("a new getUrl function identity leaves the current socket connected", () => {
  mountRealtime();
  const live = socket();
  click("Render 0");
  expect(screen.getByRole("button", { name: "Render 1" })).toBeTruthy();
  expect(socket()).toBe(live);
  expect(FakeSocket.instances).toHaveLength(2);
});

test("Strict Mode leaves a single socket and unmount closes it", () => {
  const { unmount } = mountRealtime();
  const live = socket();
  expect(live.url).toBe(getUrl(first.id));
  expect(FakeSocket.instances).toHaveLength(2);
  expect(FakeSocket.instances[0]?.close).toHaveBeenCalledOnce();
  expect(FakeSocket.peak).toBe(1);
  unmount();
  expect(live.close).toHaveBeenCalledOnce();
  expect(FakeSocket.active.size).toBe(0);
});

test("workspace switch drops pending events and ignores late and mismatched frames", () => {
  vi.useFakeTimers();
  const { client } = mountRealtime();
  const previous = socket();
  const deliverLateEvent = providerCallbacks.at(-1)!;
  const queryKey = (id: string) => workKeys.comments(id, task.id);
  const isStale = (id: string) => client.getQueryState(queryKey(id))?.isInvalidated;
  const type = "comment:deleted";
  const payload = { id: "comment", issue_id: task.id, placeholder: false };
  client.setQueryData(queryKey(first.id), { comments: [] });
  client.setQueryData(queryKey(second.id), { comments: [] });
  act(() => previous.onmessage?.(frame(first.id, type, payload)));
  expect(isStale(first.id)).toBe(false);
  click("Switch workspace");
  const current = socket();
  expect(previous.close).toHaveBeenCalledOnce();
  expect(current.url).toBe(getUrl(second.id));
  expect(FakeSocket.peak).toBe(1);
  act(() => {
    deliverLateEvent({ type, workspace_id: first.id, actor: null, payload });
    current.onmessage?.(frame(first.id, type, payload));
    vi.advanceTimersByTime(100);
  });
  expect(isStale(first.id)).toBe(false);
  expect(isStale(second.id)).toBe(false);
  act(() => current.onmessage?.(frame(second.id, type, payload)));
  expect(isStale(second.id)).toBe(false);
  act(() => vi.advanceTimersByTime(100));
  expect(isStale(second.id)).toBe(true);
});

test("4401 rechecks the session and rate-limits socket replacement after success", async () => {
  vi.useFakeTimers();
  const getMe = vi.fn().mockResolvedValue(cachedMe);
  const { client } = mountRealtime("Content", getMe);
  const comments = workKeys.comments(first.id, task.id);
  client.setQueryData(comments, { comments: [] });
  const expired = socket();
  act(() => expired.open());
  act(() => expired.onmessage?.(frame(first.id, "comment:deleted", { id: "comment", issue_id: task.id, placeholder: false })));
  await act(async () => expired.disconnect(4401));
  expect(getMe).toHaveBeenCalledOnce();
  expect(FakeSocket.active.size).toBe(1);
  const replacement = socket();
  expect(replacement).not.toBe(expired);
  expect(client.getQueryState(comments)?.isInvalidated).toBe(false);
  await act(async () => replacement.open());
  expect(screen.queryByText(t("realtimeDisconnected"))).toBeNull();

  await act(async () => replacement.disconnect(4401));
  expect(getMe).toHaveBeenCalledTimes(2);
  await act(async () => vi.advanceTimersByTimeAsync(4_999));
  expect(FakeSocket.active.size).toBe(0);
  await act(async () => vi.advanceTimersByTimeAsync(1));
  expect(socket()).not.toBe(replacement);
});

test("4401 recovers after two network failures using only the session backoff", async () => {
  vi.useFakeTimers();
  const getMe = vi.fn().mockResolvedValue(cachedMe)
    .mockRejectedValueOnce(new ApiError("Network unavailable", { status: 0, code: "network" }))
    .mockRejectedValueOnce(new ApiError("Network unavailable", { status: 0, code: "network" }));
  mountRealtime("Content", getMe);
  const expired = socket();
  await act(async () => expired.disconnect(4401));
  expect(getMe).toHaveBeenCalledTimes(1);
  for (const [attempt, delay] of [5_000, 10_000].entries()) {
    await act(async () => vi.advanceTimersByTimeAsync(delay - 1));
    expect(FakeSocket.active.size).toBe(0);
    expect(getMe).toHaveBeenCalledTimes(attempt + 1);
    await act(async () => vi.advanceTimersByTimeAsync(1));
    expect(getMe).toHaveBeenCalledTimes(attempt + 2);
  }
  expect(socket()).not.toBe(expired);
});

async function signOut() {
  await act(async () => click(t("accountMenu", { name: me.user.name })));
  await vi.dynamicImportSettled();
  await act(async () => { if (vi.isFakeTimers()) await vi.advanceTimersByTimeAsync(0); });
  await act(async () => fireEvent.click(screen.getByRole("menuitem", { name: t("logout") })));
}

test.each(["unmount", "workspace change", "sign-out"] as const)(
  "a pending 4401 retry is cancelled on %s", async action => {
    vi.useFakeTimers();
    const getMe = vi.fn().mockRejectedValue(new ApiError("Network unavailable", { status: 0, code: "network" }));
    const { unmount } = mountRealtime("Content", getMe);
    await act(async () => socket().disconnect(4401));
    if (action === "unmount") unmount();
    else if (action === "workspace change") click("Switch workspace");
    else {
      getMe.mockRejectedValue(new ApiError("Session expired", { status: 401, code: "unauthorized" }));
      await signOut();
    }
    const checks = getMe.mock.calls.length;
    await act(async () => vi.advanceTimersByTimeAsync(50_000));
    expect(getMe).toHaveBeenCalledTimes(checks);
  },
);

test("4401 redirects through the auth guard when the session recheck is unauthorized", async () => {
  const getMe = vi.fn().mockRejectedValue(new ApiError("Session expired", { status: 401, code: "unauthorized" }));
  const { navigation } = mountRealtime("Content", getMe);
  act(() => socket().disconnect(4401));
  await waitFor(() => expect(navigation.replace).toHaveBeenCalledWith("/login?next=%2F"));
  expect(getMe).toHaveBeenCalledOnce();
  expect(FakeSocket.active.size).toBe(0);
});

test("sign-out closes the workspace socket", async () => {
  const { navigation } = mountRealtime();
  const live = socket();
  act(() => live.open());
  await signOut();
  await waitFor(() => expect(navigation.replace).toHaveBeenCalledWith("/login"));
  expect(live.close).toHaveBeenCalledOnce();
  expect(FakeSocket.active.size).toBe(0);
});

test.each(["issue", "project"])("when another client deletes a pinned %s, the sidebar refetches", async itemType => {
  const id = "target";
  let pins = [{ id: "pin", item_type: itemType, item_id: id, title: "Pinned target",
    identifier: null, icon: null, position: 3, created_at: task.created_at }];
  const { reads } = mountLiveIssue("Content", {
    respond: ({ pathname }, method) => {
      if (pathname === "/api/pins" && method === "GET") return Response.json({ pins });
    },
  });
  await screen.findByRole("link", { name: "Pinned target" });
  pins = [];
  act(() => {
    socket().open();
    socket().onmessage?.(frame(first.id, `${itemType}:deleted`, { id }));
  });
  await waitFor(() => expect(screen.queryByRole("link", { name: "Pinned target" })).toBeNull());
  expect(reads.filter(url => url.pathname === "/api/pins")).toHaveLength(2);
});

test.each(["issue:deleted", "project:deleted", "issue_positions:changed"] as const)(
  "%s refreshes the open page", async type => {
    const isProject = type === "project:deleted";
    let changed = false;
    const { navigation } = mountLiveIssue(isProject ? <ProjectPage id={project.id} /> : <IssuePage issue={task.identifier} />, {
      respond: ({ pathname }) => {
        if (pathname === "/api/pins") return Response.json({ pins: [] });
        if (pathname === `/api/issues/${task.id}/comments`) return Response.json({ comments: [] });
        if (pathname === `/api/issues/${task.id}/activities`) return Response.json({ activities: [] });
        if (pathname === `/api/issues/${task.id}/attachments`) return Response.json({ attachments: [] });
        if (pathname === `/api/issues/${task.id}/children`) return Response.json({ issues: [] });
        if (pathname === resourcesPath) return Response.json({ resources: [] });
        if (pathname !== (isProject ? projectPath : `/api/issues/${task.identifier}`)) return;
        if (changed && type !== "issue_positions:changed") {
          return Response.json({ error: { code: "not_found", message: "Missing" } }, { status: 404 });
        }
        return Response.json(isProject ? project : { ...task, attachments: [], status_key: changed ? "done" : "todo" });
      },
    });
    await screen.findByRole("heading", { name: isProject ? project.name : task.title });
    changed = true;
    act(() => {
      socket().open();
      socket().onmessage?.(frame(first.id, type,
        type === "issue_positions:changed" ? { status_key: "done" } : { id: isProject ? project.id : task.id }));
    });
    if (type === "issue_positions:changed") {
      await waitFor(() => expect(screen.getByRole("button", { name: t("issueStatus") }).textContent).toBe(t("statusDone")));
    } else {
      await screen.findByRole("heading", { name: t(isProject ? "projectNotFound" : "issueNotFound") });
    }
    expect(navigation.replace).not.toHaveBeenCalled();
  },
);
