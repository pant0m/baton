import { paths } from "@baton/core";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, expect, test } from "vitest";
import { t } from "../i18n";
import { issue, mountIssues } from "../issues/issue-test-support";
import { setInboxActionBarHidden } from "../shared/inbox-action-bar-preference";
import { me, workspace } from "../test-support";
import { InboxPage } from "./inbox-page";

const now = new Date().toISOString();

function row(number: number, fields: Record<string, unknown> = {}) {
  return {
    id: `n${number}`, workspace_id: workspace.id, user_id: me.user.id, issue_id: `id-${number}`,
    issue_identifier: `ACM-${number}`, issue_title: `Task ${number}`, kind: "comment_mention", title: `Mentioned on ACM-${number}`,
    body: "Please look", actor_type: "member", actor_id: "bob", actor_name: "Bob", read_at: null as string | null, archived_at: null,
    snoozed_until: null, returned_at: null, created_at: now, items_count: 1, unread: true as boolean, issue_status_key: "todo", ...fields,
  };
}

type Row = ReturnType<typeof row>;

const comment = (id: string, issueId: string, body: string) => ({
  id, issue_id: issueId, author: { type: "member", id: "alice" }, body, deleted: false, revision: 1, is_note: false,
  mentions: [], attachments: [], root_id: null, reply_to_id: null, resolved_at: null, resolved_by: null, reactions: [],
  created_at: now, updated_at: now,
});

function mountInboxIssues(state: {
  inbox: Row[]; archived?: Row[]; snoozed?: Row[]; issues?: ReturnType<typeof issue>[]; holdRead?: Promise<void>;
}) {
  const tabs = { inbox: state.inbox, archived: state.archived ?? [], snoozed: state.snoozed ?? [] };
  const posts: string[] = [];
  const mounted = mountIssues(<InboxPage />, {
    issues: state.issues ?? [issue(42, "todo", { title: "Task 42" }), issue(43, "todo", { title: "Task 43" })],
    navigation: { pathname: paths.inbox(workspace.slug), search: "" },
    respond: (url, method, body) => {
      const path = url.pathname;
      if (path === "/api/reviews/mine") return Response.json({ reviews: [] });
      if (path === "/api/inbox/count") return Response.json({ unread_count: tabs.inbox.filter(item => item.unread).length });
      if (path === "/api/inbox" && method === "GET") {
        const tab = (url.searchParams.get("tab") ?? "inbox") as keyof typeof tabs;
        return Response.json({ items: tabs[tab], unread_count: 0 });
      }
      if (path.endsWith("/comments") && method === "GET") {
        return Response.json({ comments: [comment("c-old", "id-42", "Earlier note"), comment("c-new", "id-42", "Look at this")] });
      }
      if (path.endsWith("/subscribe") && method === "POST") {
        posts.push(path);
        return Response.json({ subscribed: (body as { subscribed: boolean }).subscribed, subscriber_ids: [] });
      }
      if (method === "POST" && path.startsWith("/api/inbox/")) {
        posts.push(path);
        const [, , , id, action] = path.split("/");
        const moves: Record<string, [keyof typeof tabs, keyof typeof tabs]> = {
          archive: ["inbox", "archived"], unarchive: ["archived", "inbox"], snooze: ["inbox", "snoozed"], unsnooze: ["snoozed", "inbox"],
        };
        const move = action ? moves[action] : undefined;
        const item = move && tabs[move[0]].find(entry => entry.id === id);
        if (move && item) {
          tabs[move[0]] = tabs[move[0]].filter(entry => entry !== item);
          tabs[move[1]] = [item, ...tabs[move[1]]];
        }
        if (action === "read") tabs.inbox = tabs.inbox.map(entry => entry.id === id ? { ...entry, unread: false, read_at: now } : entry);
        if (action === "read" && state.holdRead) return state.holdRead.then(() => Response.json({ id, changed: 1 }));
        return Response.json({ id, changed: 1 });
      }
    },
  });
  return { ...mounted, posts, tabs };
}

const pane = () => screen.findByRole("region", { name: t("inboxIssuePane") });
const bar = async () => within(await screen.findByRole("toolbar", { name: t("inboxActionBar") }));

afterEach(() => setInboxActionBarHidden(false));

test("an issue row shows how many notifications it holds and opens the full issue at the notified comment", async () => {
  const { posts } = mountInboxIssues({ inbox: [
    row(42, { items_count: 3, details: { comment_id: "c-new" } }),
    row(43, { unread: false, read_at: now, returned_at: new Date(Date.now() - 60_000).toISOString(), snooze_arrivals: 2 }),
  ] });
  const list = within(await screen.findByRole("list", { name: t("inboxTabInbox") }));
  const busy = (await list.findByText("Task 42")).closest("li")!;
  expect(within(busy).getByText(t("inboxRowCount", { count: 3 }))).toBeTruthy();
  expect(within(busy).getByText(t("statusTodo"))).toBeTruthy();
  // A read row that came back from a snooze is not marked as returned; an unread one is.
  expect(list.queryByText(t("inboxReturned"))).toBeNull();

  fireEvent.click(within(busy).getByRole("button", { name: /Task 42/u }));
  const detail = within(await pane());
  expect(await detail.findByRole("heading", { level: 1, name: "Task 42" })).toBeTruthy();
  expect(detail.getByRole("link", { name: t("inboxOpenInIssuePage") }).getAttribute("href")).toBe(paths.issue(workspace.slug, "ACM-42"));
  await waitFor(() => expect(posts).toContain("/api/inbox/n42/read"));
  const target = (await detail.findByText("Look at this")).closest("article");
  await waitFor(() => expect(target?.dataset.highlighted).toBe("true"));
  // Reading the row keeps it in the list.
  expect(list.getByText("Task 42")).toBeTruthy();
});

test("the action bar archives, opens the next row, and Z brings the issue back", async () => {
  const { posts } = mountInboxIssues({ inbox: [row(42), row(43)] });
  fireEvent.click(await screen.findByRole("button", { name: /Task 42/u }));
  fireEvent.click((await bar()).getByRole("button", { name: t("inboxArchive") }));
  await waitFor(() => expect(posts).toContain("/api/inbox/n42/archive"));
  expect(await within(await pane()).findByRole("heading", { level: 1, name: "Task 43" })).toBeTruthy();
  // The row that opens in its place is read like any opened row.
  await waitFor(() => expect(posts).toContain("/api/inbox/n43/read"));

  fireEvent.keyDown(window, { key: "z" });
  await waitFor(() => expect(posts).toContain("/api/inbox/n42/unarchive"));
  expect(await within(await pane()).findByRole("heading", { level: 1, name: "Task 42" })).toBeTruthy();
});

test("E archives a row that is still being marked read after opening", async () => {
  let release = () => {};
  const { posts } = mountInboxIssues({ inbox: [row(42), row(43)], holdRead: new Promise<void>(resolve => { release = resolve; }) });
  fireEvent.click(await screen.findByRole("button", { name: /Task 42/u }));
  await waitFor(() => expect(posts).toContain("/api/inbox/n42/read"));
  fireEvent.keyDown(window, { key: "e" });
  await waitFor(() => expect(posts).toContain("/api/inbox/n42/archive"));
  release();
  expect(await within(await pane()).findByRole("heading", { level: 1, name: "Task 43" })).toBeTruthy();
});

test("Shift+E unsubscribes and archives an issue the member follows but does not own", async () => {
  const { posts } = mountInboxIssues({ inbox: [row(42, { subscribed: true, assigned_to_me: true }), row(43, { subscribed: true })] });
  fireEvent.click(await screen.findByRole("button", { name: /Task 42/u }));
  await pane();
  fireEvent.click((await bar()).getByRole("button", { name: t("inboxMore") }));
  const menu = within(await screen.findByRole("menu", { name: t("inboxMore") }));
  expect(menu.queryByRole("menuitem", { name: t("inboxUnsubscribeArchive") })).toBeNull();
  fireEvent.keyDown(screen.getByRole("menu"), { key: "Escape" });
  fireEvent.keyDown(window, { key: "E", shiftKey: true });
  expect(posts.some(path => path.endsWith("/subscribe"))).toBe(false);

  fireEvent.keyDown(window, { key: "j" });
  expect(await within(await pane()).findByRole("heading", { level: 1, name: "Task 43" })).toBeTruthy();
  fireEvent.keyDown(window, { key: "E", shiftKey: true });
  await waitFor(() => expect(posts).toEqual(expect.arrayContaining(["/api/issues/id-43/subscribe", "/api/inbox/n43/archive"])));
});

test("an issue that leaves the inbox while open says why and offers undo and the next row", async () => {
  const { posts, tabs, client } = mountInboxIssues({
    inbox: [row(42), row(43)],
    issues: [issue(42, "done", { title: "Task 42" }), issue(43, "todo", { title: "Task 43" })],
  });
  fireEvent.click(await screen.findByRole("button", { name: /Task 42/u }));
  await within(await pane()).findByRole("heading", { level: 1, name: "Task 42" });
  // Finishing the issue elsewhere archives the member's row.
  tabs.archived = [tabs.inbox[0]!];
  tabs.inbox = tabs.inbox.slice(1);
  await act(() => client.invalidateQueries());
  const toolbar = await bar();
  expect(await toolbar.findByText(t("inboxLeftReason", { state: t("inboxLeftArchived"), status: t("statusDone") }))).toBeTruthy();
  expect(within(await pane()).getByRole("heading", { level: 1, name: "Task 42" })).toBeTruthy();
  // Bringing the row back leaves the issue's status alone, so the action is not called undo.
  expect(toolbar.getByRole("button", { name: new RegExp(t("inboxUnarchive"), "u") }).getAttribute("aria-keyshortcuts")).toBe("Z");
  expect(toolbar.queryByRole("button", { name: new RegExp(t("inboxUndo"), "u") })).toBeNull();

  fireEvent.keyDown(window, { key: "z" });
  await waitFor(() => expect(posts).toContain("/api/inbox/n42/unarchive"));
  await waitFor(() => expect(toolbar.queryByRole("status")).toBeNull());
  tabs.archived = [tabs.inbox[0]!];
  tabs.inbox = tabs.inbox.slice(1);
  await act(() => client.invalidateQueries());
  fireEvent.click(await toolbar.findByRole("button", { name: new RegExp(t("inboxNext"), "u") }));
  expect(await within(await pane()).findByRole("heading", { level: 1, name: "Task 43" })).toBeTruthy();
});

test("turning the floating bar off keeps the shortcuts and the back link closes the issue", async () => {
  setInboxActionBarHidden(true);
  const { posts } = mountInboxIssues({ inbox: [row(42), row(43)] });
  fireEvent.click(await screen.findByRole("button", { name: /Task 42/u }));
  const detail = within(await pane());
  await detail.findByRole("heading", { level: 1, name: "Task 42" });
  expect(screen.queryByRole("toolbar", { name: t("inboxActionBar") })).toBeNull();
  fireEvent.keyDown(window, { key: "h" });
  expect(await screen.findByRole("dialog", { name: t("inboxSnooze") })).toBeTruthy();
  fireEvent.click(within(screen.getByRole("dialog", { name: t("inboxSnooze") })).getByRole("button", { name: t("cancel") }));
  fireEvent.keyDown(window, { key: "e" });
  await waitFor(() => expect(posts).toContain("/api/inbox/n42/archive"));

  fireEvent.click(within(await pane()).getByRole("button", { name: t("inboxBackToList") }));
  await waitFor(() => expect(screen.queryByRole("region", { name: t("inboxIssuePane") })).toBeNull());
});
