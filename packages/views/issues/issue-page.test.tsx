import { applyRealtimeEvents, createApiClient, type Me, type UploadRequest } from "@baton/core";
import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { t } from "../i18n";
import { AuthGuard } from "../shared/auth-guard";
import { WorkspaceGuard } from "../platform/workspace-guard";
import { activeAgent, archivedAgent, click, fill, me, setup, workspace } from "../test-support";
import { failure, issue, project } from "./issue-test-support";
import { IssuePage } from "./issue-page";

const date = "2026-11-27T00:00:00Z";
const aliceId = "12345678-aaaa-4aaa-aaaa-123456789abc";
const fileId = "12345678-bbbb-4bbb-abbb-123456789abc";
const newFileId = "12345678-cccc-4ccc-accc-123456789abc";
const aliceName = "Alice [QA] \\ `team";
const actor = { type: "member", id: aliceId };
const parent = { ...issue(12, "todo", { project_id: project.id, sub_issue_count: 2, sub_issue_done_count: 1 }),
  description: `[Guide](/api/attachments/${fileId})` };
const file = { id: fileId, filename: "Guide.pdf", content_type: "application/pdf", size: 2048,
  url: `/api/attachments/${fileId}`, created_at: date };
const upload = { ...file, id: newFileId, filename: "Photo.png", url: `/api/attachments/${newFileId}`, content_type: "image/png" };

function comment(fields: Partial<{ id: string; root_id: string; reply_to_id: string; body: string; deleted: boolean; is_note: boolean; author: typeof actor; attachments: typeof file[] }> = {}) {
  return { id: "root", root_id: null, reply_to_id: null, body: "Initial comment", deleted: false, is_note: false,
    issue_id: parent.id, author: actor, revision: 1, mentions: [], created_at: date, updated_at: date, ...fields };
}

class FakeUpload implements UploadRequest {
  static last: FakeUpload;
  upload: UploadRequest["upload"] = { onprogress: null };
  onload: UploadRequest["onload"] = null;
  onerror: UploadRequest["onerror"] = null;
  onabort: UploadRequest["onabort"] = null;
  status = 0;
  responseText = "";
  withCredentials = false;
  open() { FakeUpload.last = this; }
  setRequestHeader() {}
  getResponseHeader() { return null; }
  send() {}
  abort = vi.fn(() => this.onabort?.(new ProgressEvent("abort")));
  progress(loaded: number) {
    this.upload.onprogress?.(new ProgressEvent("progress", { loaded, total: 100, lengthComputable: true }));
  }
  finish(status: number, body: unknown) {
    this.status = status;
    this.responseText = JSON.stringify(body);
    this.onload?.(new ProgressEvent("load"));
  }
}

type Write = { path: string; method: string; body: unknown };
const endpoint = `/api/issues/${parent.id}`;
function mount(options: {
  ref?: string;
  creator?: { type: string; id: string };
  assignee?: { type: string; id: string };
  role?: Me["workspaces"][number]["role"];
  comments?: ReturnType<typeof comment>[];
  projectUnavailable?: boolean;
  statusKey?: string;
  refuseParent?: string;
  respond?: (write: Write, search: URLSearchParams) => Response | Promise<Response> | undefined;
} = {}) {
  const ref = options.ref ?? parent.identifier;
  const writes: Write[] = [];
  const backlog = options.statusKey === "backlog" ? ["backlog"] : [];
  let record = { ...parent, status_key: options.statusKey ?? parent.status_key, creator: options.creator ?? parent.creator, assignee: options.assignee ?? parent.assignee, attachments: [file] };
  let comments = options.comments ?? [comment()];
  let pins: object[] = [];
  const fetch = vi.fn<typeof globalThis.fetch>(async (input, init) => {
    const url = new URL(String(input));
    const path = url.pathname;
    const method = init?.method ?? "GET";
    const body: unknown = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
    const req = { path, method, body };
    if (method !== "GET" && path !== endpoint + "/comments/preview" && !path.endsWith("/collab-ticket")) writes.push(req);
    const overridden = options.respond?.(req, url.searchParams);
    if (overridden) return overridden;
    if (path === endpoint + "/comments/preview") return Response.json({ recipients: [] });
    if (path === "/api/agents") return Response.json({ agents: [] });
    if (path === "/api/labels") return Response.json({ labels: [
      { id: "bug", name: "Bug", color: "#ef4444", description: "", created_at: date, updated_at: date },
      { id: "ui", name: "UI", color: "#3b82f6", description: "", created_at: date, updated_at: date },
    ] });
    if (path === "/api/issue-types") return Response.json({ issue_types: [
      { id: "type-task", key: "task", name: "通用任务", color: "#64748b", icon: "task", description: "", default_assignee: null, workflow_id: null, acceptance_template: "", fields: [], is_builtin: true, position: 0, created_at: date, updated_at: date },
    ] });
    if (path === "/api/issue-properties") return Response.json({ issue_properties: [] });
    if (path === "/api/members") return Response.json({ members: [
      { user_id: aliceId, name: aliceName, email: "a@example.test", role: "member" },
      { user_id: "bob", name: "Bob", email: "b@example.test", role: "member" },
    ] });
    if (path === "/api/projects") return Response.json({ projects: [project] });
    if (path === "/api/projects/atlas") return options.projectUnavailable ? failure("not_found", 404) : Response.json(project);
    const status = (key: string) => ({ key, name: key, category: "started", position: 0, color: "#123456", is_builtin: key !== "review" });
    if (path === "/api/statuses") return Response.json({ statuses: [...backlog, "todo", "done", "review"].map(status) });
    if (path === "/api/workflows") return Response.json({ workflows: ["custom", "default"].map(id => ({
      id, name: id, description: "", is_default: id === "default", created_by: null, created_at: date, updated_at: date,
      steps: (id === "custom" ? [...backlog, "todo", "done"] : ["todo", "review"]).map((status_key, position) => ({
        status_key, position, handler: status_key === "done" ? actor : { type: "none", id: null }, instructions: "",
        next_status_key: null, back_status_key: null, effective_next_status_key: null,
      })),
    })) });
    if (method === "POST" && path === "/api/issues") return Response.json(issue(14));
    if (path === endpoint || path === `/api/issues/${parent.identifier}`) {
      if (method === "DELETE") return new Response(null, { status: 204 });
      if (method === "PATCH" && body && typeof body === "object") {
        if ("parent_id" in body && body.parent_id === options.refuseParent && options.refuseParent) return failure("parent_cycle");
        record = { ...record, ...body, revision: record.revision + 1 };
      }
      return Response.json(record);
    }
    if (path === endpoint + "/usage") return Response.json({ totals: {
      run_count: 0, retry_count: 0, input_tokens: 0, output_tokens: 0, cache_read_tokens: 0,
      cache_write_tokens: 0, total_tokens: 0, cost_usd: null, cost_missing_runs: 0,
    }, by_agent: [] });
    if (path === "/api/agents/workload") return Response.json({ agents: [] });
    if (path === endpoint + "/runs") return Response.json({ runs: [], next_cursor: null });
    if (path === endpoint + "/children") return Response.json({ issues: [issue(13, "done")] }, { headers: { "X-Baton-Truncated": "true" } });
    if (path === endpoint + "/comments") {
      if (method === "POST" && body && typeof body === "object") {
        const added = { ...comment({ id: "new" }), ...body };
        comments = [...comments, added];
        return Response.json({ comment: added, triggered_runs: [], run_inputs: [] }, { status: 201 });
      }
      return Response.json({ comments });
    }
    if (path === "/api/comments/root" && method === "PATCH" && body && typeof body === "object") {
      const edited = { ...comment(), ...body, revision: 3 };
      comments = comments.map(entry => entry.id === edited.id ? edited : entry);
      return Response.json(edited);
    }
    if (path === endpoint + "/activities") return Response.json({ activities: [] });
    if (path === endpoint + "/summons") return Response.json({ summons: [] });
    if (path === endpoint + "/deliverables") return Response.json({ deliverables: [] });
    if (path === endpoint + "/peer-asks") return Response.json({ peer_asks: [] });
    if (path === endpoint + "/wakeups") return Response.json({ wakeups: [] });
    if (path === endpoint + "/dependencies") return Response.json({ waiting_on: [], blocking: [] });
    if (path === endpoint + "/attachments") return Response.json({ attachments: [
      { ...file, comment_id: null }, { ...upload, comment_id: "root" },
    ] });
    if (path.startsWith("/api/attachments/") && method === "DELETE") return new Response(null, { status: 204 });
    if (path === "/api/pins" && method === "POST") {
      const pin = { id: "pin", item_type: "issue", item_id: parent.id, title: parent.title,
        identifier: parent.identifier, icon: null, position: 0, created_at: date };
      pins = [pin];
      return Response.json(pin);
    }
    if (path === "/api/pins") return Response.json({ pins });
    if (path === `/api/pins/issue/${parent.id}` && method === "DELETE") {
      pins = [];
      return new Response(null, { status: 204 });
    }
    return failure("not_found", 404);
  });
  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => workspace.id,
    XMLHttpRequestImpl: FakeUpload });
  const viewer: Me = { ...me, workspaces: [{ ...workspace, role: options.role ?? workspace.role }] };
  return { writes, fetch, ...setup(<AuthGuard><WorkspaceGuard slug={workspace.slug}>
    <IssuePage issue={ref} apiBase="https://baton.test" />
  </WorkspaceGuard></AuthGuard>, { api, cachedMe: viewer }) };
}

const getButton = (name: string) => screen.findByRole("button", { name });
const stale = (current: object) => Response.json({ error: { code: "stale_revision", message: "stale", current } }, { status: 409 });

async function openProperty(name: string) {
  await waitFor(() => expect(screen.getByRole("button", { name })).toHaveProperty("disabled", false));
  fireEvent.click(await getButton(name));
  return within(await screen.findByRole("menu", { name }));
}

async function selectProperty(name: string, option: string) {
  const menu = await openProperty(name);
  fireEvent.click(await menu.findByRole("menuitemradio", { name: option }));
}

async function openAddMenu(menu: string, item: string) {
  fireEvent.click(await getButton(menu));
  fireEvent.click(await screen.findByRole("menuitem", { name: item }));
}

test("the issue page shows only set optional properties and can add a priority by keyboard", async () => {
  const page = mount();
  const sidebar = await screen.findByRole("complementary", { name: t("issueFields") });
  expect(within(sidebar).queryByRole("button", { name: t("projectPriority") })).toBeNull();
  expect(within(sidebar).queryByLabelText(t("issueDueDate"))).toBeNull();
  expect(within(sidebar).queryByRole("region", { name: t("issueDependencies") })).toBeNull();
  await openAddMenu(t("issueAddProperty"), t("projectPriority"));
  fireEvent.keyDown(await screen.findByRole("searchbox"), { key: "Escape" });
  expect(within(sidebar).queryByRole("button", { name: t("projectPriority") })).toBeNull();
  expect(document.activeElement).toBe(screen.getByRole("button", { name: t("issueAddProperty") }));
  await openAddMenu(t("issueAddProperty"), t("projectPriority"));
  const search = await screen.findByRole("searchbox", { name: t("issuePropertySearch", { property: t("projectPriority") }) });
  expect(document.activeElement).toBe(search);
  fireEvent.change(search, { target: { value: t("issuePriorityHigh") } });
  fireEvent.keyDown(search, { key: "ArrowDown" });
  const high = await screen.findByRole("menuitemradio", { name: t("issuePriorityHigh") });
  expect(document.activeElement).toBe(high);
  fireEvent.click(high);
  await waitFor(() => expect(within(sidebar).getByRole("button", { name: t("projectPriority") }).textContent).toContain(t("issuePriorityHigh")));
  expect(page.writes.at(-1)?.body).toEqual({ priority: "high" });
  await selectProperty(t("projectPriority"), t("projectPriorityNone"));
  await waitFor(() => expect(within(sidebar).queryByRole("button", { name: t("projectPriority") })).toBeNull());
});

test("activity follows the sub-issues and supplementary sections load only when expanded", async () => {
  const page = mount();
  const activity = await screen.findByRole("region", { name: t("issueActivityHeading") });
  const creation = screen.getByText(t("issueCreatedAt"), { exact: false });
  expect(creation.querySelector("time")?.dateTime).toBe(date);
  const subIssues = await screen.findByRole("region", { name: t("issueChildren") });
  expect(subIssues.compareDocumentPosition(activity) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  expect(within(activity).getByRole("button", { name: t("issueSubscribeAction") })).toBeTruthy();
  expect(screen.queryByRole("region", { name: t("summonSectionHeading") })).toBeNull();
  expect(screen.queryByRole("region", { name: t("handoffSwimlaneHeading") })).toBeNull();
  expect(screen.queryByRole("region", { name: t("deliverablesHeading") })).toBeNull();
  expect(page.fetch.mock.calls.some(([url]) => String(url).endsWith("/summons") || String(url).endsWith("/deliverables"))).toBe(false);
  click(t("summonSectionHeading"));
  await screen.findByRole("region", { name: t("summonSectionHeading") });
  click(t("summonSectionHeading"));
  expect(screen.queryByRole("region", { name: t("summonSectionHeading") })).toBeNull();
});

test("opening by UUID replaces the URL with the identifier and missing issues link back", async () => {
  const page = mount({ ref: parent.id });
  await screen.findByRole("heading", { level: 1, name: parent.title });
  expect(page.navigation.replace).toHaveBeenCalledWith("/acme-inc/issues/ACM-12");
  page.unmount();
  mount({ ref: "missing" });
  expect((await screen.findByRole("link", { name: t("issueBackToList") })).getAttribute("href")).toBe("/acme-inc/issues");
});

test.each(["title", "body"] as const)("%s conflict compares versions and overwrites with the current revision", async field => {
  const sent = field === "body" ? '"revision":1' : '"title_revision":1';
  const { writes } = mount({ respond: ({ method, body }) => method === "PATCH" && JSON.stringify(body).includes(sent)
    ? stale(field === "body" ? { body: "Remote text", revision: 2 } :
      { title: "Remote text", description: "Remote text", revision: 5, title_revision: 2, description_revision: 4 }) : undefined });
  await edit(field, "My text");
  const dialog = await screen.findByRole("dialog", { name: t("issueConflict") });
  expect(within(dialog).getByText("Remote text")).toBeTruthy();
  expect(within(dialog).getByText("My text")).toBeTruthy();
  click(t("issueOverwrite"));
  await waitFor(() => expect(writes.at(-1)?.body).toEqual({
    [field]: "My text", [field === "body" ? "revision" : "title_revision"]: 2,
  }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
});

const remoteFile = { ...file, id: "12345678-dddd-4ddd-addd-123456789abc", filename: "Remote.pdf" };

test.each([
  { label: "retains a concurrently added file", remote: [file, remoteFile], expected: [fileId, remoteFile.id] },
  { label: "applies an explicit removal", remote: [file, remoteFile], remove: true, expected: [remoteFile.id] },
  { label: "keeps the new upload", remote: [file, remoteFile], add: true, expected: [fileId, remoteFile.id, newFileId] },
  { label: "drops a concurrently removed file", remote: [remoteFile], expected: [remoteFile.id] },
  { label: "drops a file both editors removed", remote: [remoteFile], remove: true, expected: [remoteFile.id] },
  { label: "keeps the conflict open after a failed refetch", remote: null, expected: [] },
])("description overwrite $label", async ({ remote, expected, remove, add }) => {
  let conflicted = false;
  const { writes } = mount({ respond: ({ method, body, path }) => {
    if (method === "PATCH" && JSON.stringify(body).includes('"description_revision":1')) {
      conflicted = true;
      return stale({ title: parent.title, description: "Remote text", revision: 2, title_revision: 1, description_revision: 2 });
    }
    if (method === "GET" && conflicted && (path === endpoint || path === "/api/issues/ACM-12")) {
      return remote ? Response.json({ ...parent, description: "Latest text", revision: 4, title_revision: 2, description_revision: 3, attachments: remote }) :
        failure("forbidden", 403);
    }
  } });
  fireEvent.click(await getButton(t("issueEditDescription")));
  const region = screen.getByRole("region", { name: t("issueDescription") });
  fireEvent.change(within(region).getByRole("textbox", { name: t("issueDescription") }), { target: { value: "My text" } });
  if (remove) fireEvent.click(within(region).getByRole("button", { name: t("issueRemoveNamedAttachment", { name: file.filename }) }));
  let description = "My text";
  if (add) {
    fireEvent.change(within(region).getByLabelText(t("issueAttachFiles")), { target: { files: [new File(["x"], upload.filename)] } });
    FakeUpload.last.finish(201, upload);
    description += `![Photo.png](${upload.url})`;
    await within(region).findByDisplayValue(description);
  }
  click(t("save"));
  const dialog = await screen.findByRole("dialog", { name: t("issueConflict") });
  expect(within(dialog).getByText("Remote text")).toBeTruthy();
  expect(within(dialog).getByText(description)).toBeTruthy();
  click(t("issueOverwrite"));
  if (remote) {
    await waitFor(() => expect(writes[1]).toEqual({
      path: endpoint, method: "PATCH", body: { description, description_attachment_ids: expected, description_revision: 3 },
    }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  } else {
    expect((await within(dialog).findByRole("alert")).textContent).toBe(t("errorForbidden"));
    expect(within(dialog).getByText(description)).toBeTruthy();
    expect(writes).toHaveLength(1);
  }
});

test.each(["title", "description", "body"] as const)("%s conflict can discard and show the server text", async field => {
  let wrote = false;
  const { writes } = mount({ respond: ({ method, path }) => {
    if (method === "PATCH") {
      wrote = true;
      return stale(field === "body" ? { body: "Remote text", revision: 2 } :
        { title: "Remote text", description: "Remote text", revision: 2 });
    }
    if (method === "GET" && wrote && path === endpoint + "/comments" && field === "body") {
      return Response.json({ comments: [comment({ body: "Remote text" })] });
    }
    if (method === "GET" && wrote && path === "/api/issues/ACM-12" && field !== "body") {
      return Response.json({ ...parent, [field]: field === "description" ? "Refetched description" : "Remote text",
        revision: 2, attachments: [file] });
    }
  } });
  await edit(field, "My text");
  await screen.findByRole("dialog");
  click(t("issueDiscard"));
  expect(await screen.findByText(field === "description" ? "Refetched description" : "Remote text")).toBeTruthy();
  expect(screen.queryByDisplayValue("My text")).toBeNull();
  expect(writes).toHaveLength(1);
});

async function edit(field: "title" | "description" | "body", text: string) {
  if (field === "title") {
    fireEvent.click(await screen.findByRole("heading", { level: 1 }));
    const textbox = screen.getByRole("textbox", { name: t("issueTitle") });
    fireEvent.change(textbox, { target: { value: text } });
    fireEvent.blur(textbox);
    return;
  }
  if (field === "body") {
    fireEvent.click(await getButton(t("commentMoreActions")));
    fireEvent.click(await screen.findByRole("menuitem", { name: t("issueEditComment") }));
    const textbox = screen.getByRole("textbox", { name: t("issueEditCommentBody") });
    fireEvent.change(textbox, { target: { value: text } });
    click(t("save"));
    return;
  }
  fireEvent.click(await getButton(t("issueEditDescription")));
  const textbox = screen.getByRole("textbox", { name: t("issueDescription") });
  fireEvent.change(textbox, { target: { value: text } });
  click(t("save"));
}

test("status uses the project workflow and handoff confirmation and sends no revision", async () => {
  const { writes } = mount();
  const menu = await openProperty(t("issueStatus"));
  expect(menu.getAllByRole("menuitemradio")).toHaveLength(2);
  expect(menu.queryByRole("menuitemradio", { name: "review" })).toBeNull();
  fireEvent.click(menu.getByRole("menuitemradio", { name: t("statusDone") }));
  await screen.findByRole("dialog", { name: t("issueConfirmMove") });
  expect(writes).toHaveLength(0);
  click(t("issueConfirmMove"));
  await waitFor(() => expect(writes.at(-1)?.body).toEqual({ status_key: "done" }));
  await openAddMenu(t("issueAddProperty"), t("projectPriority"));
  fireEvent.click(await screen.findByRole("menuitemradio", { name: t("projectPriorityHigh") }));
  await waitFor(() => expect(writes.at(-1)?.body).toEqual({ priority: "high" }));
});

test("the status picker saves directly if the configured handler has departed", async () => {
  const { writes } = mount({
    respond: ({ path }) => path === "/api/members" ? Response.json({
      members: [{ user_id: "bob", name: "Bob", email: "b@example.test", role: "member" }],
    }) : undefined,
  });
  await waitFor(() => expect(screen.getByRole("button", { name: t("issueOwnerLabel") })).toHaveProperty("disabled", false));
  await selectProperty(t("issueStatus"), t("statusDone"));
  expect(screen.queryByRole("dialog", { name: t("issueConfirmMove") })).toBeNull();
  await waitFor(() => expect(writes).toEqual([{ path: endpoint, method: "PATCH", body: { status_key: "done" } }]));
});

test("a pending handoff prompt submits the status when the member list shows the handler has departed", async () => {
  let resolveMembers!: (response: Response) => void;
  const memberResponse = new Promise<Response>(resolve => { resolveMembers = resolve; });
  const { client, writes } = mount({ respond: ({ path }) => path === "/api/members" ? memberResponse : undefined });
  const field = await screen.findByRole<HTMLButtonElement>("button", { name: t("issueStatus") });
  await waitFor(() => expect(field.disabled).toBe(false));
  await selectProperty(t("issueStatus"), t("statusDone"));
  const dialog = await screen.findByRole("dialog", { name: t("issueConfirmMove") });
  expect(dialog.textContent).toContain(t("issueConfiguredHandler"));
  expect(writes).toHaveLength(0);
  resolveMembers(Response.json({ members: [] }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  await waitFor(() => {
    expect(field.textContent).toContain(t("statusDone"));
    expect(field.disabled).toBe(false);
  });
  await waitFor(() => expect(client.isMutating()).toBe(0));
  await act(async () => new Promise(resolve => setTimeout(resolve, 0)));
  expect(writes).toEqual([{ path: endpoint, method: "PATCH", body: { status_key: "done" } }]);
});

test("the status picker fails closed when its project fails to load", async () => {
  const { writes } = mount({ projectUnavailable: true });
  const field = await screen.findByRole<HTMLButtonElement>("button", { name: t("issueStatus") });
  await screen.findByText(t("errorNotFound"));
  expect(field.disabled).toBe(true);
  expect(field.textContent).toContain(t("statusTodo"));
  expect(writes).toHaveLength(0);
});

test("sub-issues show count and truncation and create through parent inheritance", async () => {
  const { writes } = mount();
  expect((await screen.findByRole("link", { name: /ACM-13.*Task 13/ })).getAttribute("href")).toBe("/acme-inc/issues/ACM-13");
  expect(screen.getByText("1/2")).toBeTruthy();
  expect(screen.getByText(t("issueChildrenTruncated"))).toBeTruthy();
  click(t("issueNewChild"));
  fill(t("issueNewChildTitle"), "  New child  ");
  click(t("issueCreate"));
  await waitFor(() => expect(writes[0]).toEqual({ path: "/api/issues", method: "POST", body: { title: "New child", parent_id: parent.id } }));
});

test("timeline displays a deleted root with a note reply and enforces comment action permissions", async () => {
  mount({ role: "member", comments: [comment({ deleted: true }), comment({
    id: "reply", root_id: "root", reply_to_id: "removed", body: "A note reply", is_note: true,
  })] });
  expect(await screen.findByText(t("issueCommentDeleted"))).toBeTruthy();
  expect(screen.getByText("A note reply")).toBeTruthy();
  expect(screen.getByText(t("issueCommentNote"))).toBeTruthy();
  fireEvent.click(await getButton(t("commentMoreActions")));
  expect(screen.queryByRole("menuitem", { name: t("issueEditComment") })).toBeNull();
  expect(screen.queryByRole("menuitem", { name: t("issueDeleteComment") })).toBeNull();
  expect(screen.getAllByRole("button", { name: t("issueReply") })).toHaveLength(1);
});

test("keyboard mention escapes brackets, backslash and backtick and shows the current member name", async () => {
  const { writes } = mount();
  const textarea = await screen.findByRole("textbox", { name: t("issueCommentBody") });
  fireEvent.change(textarea, { target: { value: "@", selectionStart: 1, selectionEnd: 1 } });
  expect(await screen.findByRole("listbox", { name: t("mentionActors") })).toBeTruthy();
  fireEvent.keyDown(textarea, { key: "ArrowDown" });
  fireEvent.keyDown(textarea, { key: "ArrowUp" });
  fireEvent.keyDown(textarea, { key: "Enter" });
  const body = String.raw`[@Alice \[QA\] \\ \`team](mention://member/${aliceId}) `;
  // The input shows the plain name; the canonical, escaped link is what gets sent.
  expect((textarea as HTMLTextAreaElement).value).toBe(`@${aliceName} `);
  click(t("issueSend"));
  await waitFor(() => expect(writes[0]?.body).toEqual({ body, attachment_ids: [], client_op_id: expect.any(String) }));
  expect(await screen.findByText("@" + aliceName)).toBeTruthy();
});

test("attachment upload shows progress, aborts, and retries while keeping the draft", async () => {
  const { writes } = mount();
  await getButton(t("issueSend"));
  fill(t("issueCommentBody"), "Draft");
  const input = screen.getByLabelText(t("issueAttachFiles"));
  const photo = new File(["photo"], "Photo.png", { type: "image/png" });
  fireEvent.change(input, { target: { files: [photo] } });
  const first = FakeUpload.last;
  first.progress(45);
  await waitFor(() => expect(screen.getByRole("progressbar").getAttribute("value")).toBe("45"));
  click(t("issueCancelNamedUpload", { name: photo.name }));
  expect(first.abort).toHaveBeenCalledOnce();
  fireEvent.change(input, { target: { files: [photo] } });
  FakeUpload.last.finish(413, { error: { code: "file_too_large", message: "large" } });
  expect(await screen.findByText(t("errorFileTooLarge"))).toBeTruthy();
  expect(screen.getByDisplayValue("Draft")).toBeTruthy();
  click(t("retry"));
  FakeUpload.last.finish(201, upload);
  await screen.findByDisplayValue(/!\[Photo.png\]/);
  click(t("issueSend"));
  await waitFor(() => expect(writes[0]?.body).toEqual({
    body: `Draft![Photo.png](${upload.url})`, attachment_ids: [newFileId], client_op_id: expect.any(String),
  }));
});

test("failed comment send keeps the body and finished uploads", async () => {
  mount({ respond: ({ method }) => method === "POST" ? failure("forbidden", 403) : undefined });
  await getButton(t("issueSend"));
  fill(t("issueCommentBody"), "Draft");
  fireEvent.change(screen.getByLabelText(t("issueAttachFiles")), { target: { files: [new File(["x"], "Photo.png")] } });
  FakeUpload.last.finish(201, upload);
  await screen.findByDisplayValue(/!\[Photo.png\]/);
  click(t("issueSend"));
  expect(await screen.findByText(t("errorForbidden"))).toBeTruthy();
  expect(screen.getByDisplayValue(/Draft!\[Photo.png\]/)).toBeTruthy();
  click(t("issueRemoveNamedAttachment", { name: upload.filename }));
  await waitFor(() => expect(screen.getByDisplayValue("Draft")).toBeTruthy());
});

test("description saves text, retained attachment IDs, new uploads and revision together", async () => {
  const { writes } = mount();
  fireEvent.click(await getButton(t("issueEditDescription")));
  fireEvent.change(screen.getByRole("textbox", { name: t("issueDescription") }), { target: { value: "Removed the link" } });
  const region = screen.getByRole("region", { name: t("issueDescription") });
  fireEvent.change(within(region).getByLabelText(t("issueAttachFiles")), { target: { files: [new File(["x"], "Photo.png")] } });
  FakeUpload.last.finish(201, upload);
  await screen.findByDisplayValue(/Removed the link!\[Photo.png\]/);
  click(t("issuePreview"));
  expect(within(region).getByRole("img", { name: "Photo.png" })).toBeTruthy();
  click(t("save"));
  await waitFor(() => expect(writes[0]?.body).toEqual({
    description: `Removed the link![Photo.png](${upload.url})`, description_attachment_ids: [fileId, newFileId], description_revision: 1,
  }));
});

test("a comment shows its own image as a thumbnail and lists its download attachments with sizes", async () => {
  mount({ comments: [comment({ attachments: [file, upload] }), comment({ id: "other", body: "Other comment" })] });
  const first = (await screen.findByText("Initial comment")).closest("article");
  const second = (await screen.findByText("Other comment")).closest("article");
  if (!first || !second) throw Error("Comment articles are missing");
  expect(within(first).getByRole("link", { name: file.filename }).getAttribute("href")).toBe(`https://baton.test${file.url}?download=1`);
  const thumbnail = within(first).getByRole("button", { name: t("markdownImageOpen", { name: upload.filename }) });
  expect(thumbnail.querySelector("img")?.getAttribute("src")).toBe(`https://baton.test${upload.url}`);
  expect(within(first).queryByRole("link", { name: upload.filename })).toBeNull();
  expect(within(first).getAllByText("2 KiB")).toHaveLength(1);
  expect(within(second).queryByRole("list")).toBeNull();
});

test("files lists description and comment attachments and pin toggles", async () => {
  const { writes } = mount();
  expect((await screen.findByRole("link", { name: "Guide.pdf" })).getAttribute("href")).toBe(`https://baton.test${file.url}?download=1`);
  expect(screen.getByRole("link", { name: "Photo.png" }).getAttribute("href")).toBe("https://baton.test" + upload.url);
  fireEvent.click(await getButton(t("issueMoreActions")));
  fireEvent.click(await screen.findByRole("menuitem", { name: t("issueActionPinToSidebar") }));
  await waitFor(() => expect(writes).toHaveLength(1));
  fireEvent.click(await getButton(t("issueMoreActions")));
  fireEvent.click(await screen.findByRole("menuitem", { name: t("issueActionUnpinFromSidebar") }));
  await waitFor(() => expect(writes).toHaveLength(2));
  fireEvent.click(await getButton(t("issueMoreActions")));
  expect(await screen.findByRole("menuitem", { name: t("issueActionPinToSidebar") })).toBeTruthy();
  expect(writes.map(({ method, body }) => [method, body])).toEqual([
    ["POST", { item_type: "issue", item_id: parent.id }], ["DELETE", undefined],
  ]);
});

test("deletion explains child preservation and navigates only after confirmation", async () => {
  let finish!: (response: Response) => void;
  const response = new Promise<Response>(resolve => { finish = resolve; });
  const { navigation, writes } = mount({ respond: ({ method }) => method === "DELETE" ? response : undefined });
  fireEvent.click(await getButton(t("issueMoreActions")));
  fireEvent.click(await screen.findByRole("menuitem", { name: t("issueDelete") }));
  expect(screen.getByText(t("issueDeleteWarning"))).toBeTruthy();
  expect(writes).toHaveLength(0);
  click(t("issueConfirmDelete"));
  expect(navigation.push).not.toHaveBeenCalled();
  finish(new Response(null, { status: 204 }));
  await waitFor(() => expect(navigation.push).toHaveBeenCalledWith("/acme-inc/issues"));
});

test("title Escape cancels and Enter saves a nonblank trimmed title", async () => {
  const { writes } = mount();
  fireEvent.click(await screen.findByRole("heading", { level: 1 }));
  fill(t("issueTitle"), "Unsaved");
  fireEvent.keyDown(screen.getByRole("textbox", { name: t("issueTitle") }), { key: "Escape" });
  expect(screen.getByRole("heading", { level: 1 }).textContent).toBe(parent.title);
  expect(writes).toHaveLength(0);
  fireEvent.click(screen.getByRole("heading", { level: 1 }));
  const control = screen.getByRole("textbox", { name: t("issueTitle") });
  fill(t("issueTitle"), "   ");
  fireEvent.keyDown(control, { key: "Enter" });
  expect(screen.getByText(t("issueTitleRequired"))).toBeTruthy();
  expect(writes).toHaveLength(0);
  fill(t("issueTitle"), "  Trimmed title  ");
  fireEvent.keyDown(control, { key: "Enter" });
  expect(await screen.findByRole("heading", { level: 1, name: "Trimmed title" })).toBeTruthy();
  expect(writes.map(write => write.body)).toEqual([{ title: "Trimmed title", title_revision: 1 }]);
});

test("parent lookup and dates send single-field patches and show parent and date validation locally", async () => {
  const candidate = issue(15);
  const { writes } = mount({ respond: ({ path }) => {
    if (path === "/api/issues/ACM-15" || path === "/api/issues/id-15") return Response.json(candidate);
    if (path === "/api/issues/ACM-16") return Response.json(issue(16));
  }, refuseParent: "id-16" });
  await openAddMenu(t("issueAddRelation"), t("issueParent"));
  const parentField = await screen.findByRole("textbox", { name: t("issueParent") });
  fill(t("issueParent"), "ACM-99");
  fireEvent.blur(parentField);
  expect(await screen.findByText(t("issueParentMissing"))).toBeTruthy();
  fill(t("issueParent"), "ACM-16");
  click(t("issueSetParent"));
  expect(await screen.findByText(t("errorParentCycle"))).toBeTruthy();
  fill(t("issueParent"), "ACM-15");
  click(t("issueSetParent"));
  await screen.findByRole("link", { name: /ACM-15 Task 15/u });
  expect(writes.at(-1)?.body).toEqual({ parent_id: candidate.id });
  await openAddMenu(t("issueAddRelation"), t("issueParent"));
  const clear = await getButton(t("issueClearParent"));
  fireEvent.click(clear);
  await waitFor(() => expect(writes.at(-1)?.body).toEqual({ parent_id: null }));
  await openAddMenu(t("issueAddProperty"), t("issueDates"));
  const start = await screen.findByLabelText(t("projectStartDate"));
  fill(t("projectStartDate"), "2026-11-27");
  fireEvent.keyDown(start, { key: "Enter" });
  await waitFor(() => expect(writes.at(-1)?.body).toEqual({ start_date: "2026-11-27" }));
  await waitFor(() => expect(start.getAttribute("aria-busy")).toBeNull());
  fill(t("issueDueDate"), "2026-11-26");
  fireEvent.blur(screen.getByLabelText(t("issueDueDate")));
  expect(await screen.findByText(t("issueDateOrder"))).toBeTruthy();
  expect(writes.at(-1)?.body).toEqual({ start_date: "2026-11-27" });
  fill(t("issueDueDate"), "2026-11-28");
  fireEvent.blur(screen.getByLabelText(t("issueDueDate")));
  await waitFor(() => expect(writes.at(-1)?.body).toEqual({ due_date: "2026-11-28" }));
});

test("discarding a description removal leaves stored files intact and saving removes via the revisioned patch", async () => {
  const { writes } = mount();
  fireEvent.click(await getButton(t("issueEditDescription")));
  let desc = within(screen.getByRole("region", { name: t("issueDescription") }));
  fireEvent.click(desc.getByRole("button", { name: t("issueRemoveNamedAttachment", { name: file.filename }) }));
  fireEvent.click(desc.getByRole("button", { name: t("cancel") }));
  expect(writes).toHaveLength(0);
  fireEvent.click(await getButton(t("issueEditDescription")));
  desc = within(screen.getByRole("region", { name: t("issueDescription") }));
  fireEvent.click(desc.getByRole("button", { name: t("issueRemoveNamedAttachment", { name: file.filename }) }));
  fireEvent.click(desc.getByRole("button", { name: t("save") }));
  await waitFor(() => expect(writes.map(write => [write.method, write.body])).toEqual([
    ["PATCH", { description: parent.description, description_revision: 1, description_attachment_ids: [] }],
  ]));
});

test("reply posts the target and removes finished uploads before sending", async () => {
  const { writes } = mount();
  fireEvent.click(await getButton(t("issueReply")));
  fill(t("issueReplyBody"), "Reply draft");
  const timeline = within(screen.getByRole("region", { name: t("issueActivityHeading") }));
  const input = timeline.getAllByLabelText(t("issueAttachFiles"))[0];
  if (!input) throw new Error("Reply upload input was unavailable");
  fireEvent.change(input, { target: { files: [new File(["x"], "Photo.png")] } });
  FakeUpload.last.finish(201, upload);
  await screen.findByDisplayValue(/!\[Photo.png\]/);
  click(t("issueRemoveNamedAttachment", { name: upload.filename }));
  await screen.findByDisplayValue("Reply draft");
  const reply = screen.getByLabelText(t("issueReplyBody")).closest("form");
  if (!reply) throw Error("Reply form is missing");
  fireEvent.click(within(reply).getByRole("button", { name: t("issueSend") }));
  await waitFor(() => expect(writes).toEqual([
    { path: upload.url, method: "DELETE", body: undefined },
    { path: endpoint + "/comments", method: "POST", body: { body: "Reply draft", reply_to_id: "root", attachment_ids: [], client_op_id: expect.any(String) } },
  ]));
});

test("timeline words handoffs with member and status names and shows older updates under a summary", async () => {
  const created_at = (minute: string) => `2026-11-26T23:${minute}:00Z`;
  const activity = (id: string, when: string, action: string, details: object) => ({
    id, issue_id: parent.id, actor, action, details, created_at: when,
  });
  mount({ respond: ({ path }) => {
    if (path === endpoint + "/activities") return Response.json({ activities: [
      activity(newFileId, "2026-11-27T00:01:00Z", "new_action", {}),
      activity(fileId, created_at("58"), "status_changed", { from: "todo", to: "review", handoff: { ...actor, from: null } }),
      activity(remoteFile.id, created_at("59"), "status_changed", { from: "review", to: "done", reason: "project_move" }),
      activity(aliceId, created_at("57"), "created", {}),
    ] }, { headers: { "X-Baton-Truncated": "true" } });
  } });
  const timeline = within(await screen.findByRole("region", { name: t("issueActivityHeading") }));
  expect(await timeline.findByText(t("issueTimelineTruncated"))).toBeTruthy();
  const list = timeline.getAllByRole("list")[0];
  if (!list) throw new Error("Timeline list was unavailable");
  const rows = Array.from(list.children);
  expect(rows).toHaveLength(3);
  const details = rows[0]?.querySelector("details");
  expect(details?.open).toBe(false);
  expect(details?.querySelector("summary")?.textContent).toBe(t("issueActivityCount", { count: 3 }));
  expect(details?.textContent).toContain(t("statusTodo"));
  expect(details?.textContent).toContain(t("statusDone"));
  expect(details?.textContent).toContain(t("issueActivityHandoff").replace("{member}", aliceName));
  expect(details?.textContent).toContain(t("issueStatusFromProjectMove", { actor: aliceName }));
  expect(details?.textContent).toContain(t("issueFoldedStatusChanges", { count: 2 }));
  expect(rows[1]?.textContent).toContain("Initial comment");
  expect(rows[2]?.textContent).toContain(t("issueActivityUnknown").replace("{actor}", aliceName));
  expect(rows[2]?.querySelector("time")?.dateTime).toBe("2026-11-27T00:01:00Z");
});

test("date segments stay local until blur and Escape restores the stored date", async () => {
  const { writes } = mount();
  await openAddMenu(t("issueAddProperty"), t("issueDates"));
  const start = await screen.findByLabelText(t("projectStartDate")) as HTMLInputElement;
  fireEvent.focus(start);
  for (const value of ["0002-11-27", "0020-11-27", "0202-11-27", "2026-11-27"]) {
    fireEvent.change(start, { target: { value } });
    expect(start.value).toBe(value);
    expect(start.disabled).toBe(false);
    expect(writes).toHaveLength(0);
  }
  fireEvent.blur(start);
  await waitFor(() => expect(writes.map(write => write.body)).toEqual([{ start_date: "2026-11-27" }]));
  await waitFor(() => expect(start.getAttribute("aria-busy")).toBeNull());
  fireEvent.focus(start);
  fireEvent.change(start, { target: { value: "2026-12-01" } });
  fireEvent.keyDown(start, { key: "Escape" });
  expect(start.value).toBe("2026-11-27");
  fireEvent.blur(start);
  expect(writes).toHaveLength(1);
});

test("the timeline resolves squad reassignments and names the lead of an archived squad", async () => {
  const squad = (id: string) => ({ type: "squad", id });
  const activity = (id: string, details: object) => ({
    id, issue_id: parent.id, actor, action: "assignee_changed", details, created_at: date,
  });
  mount({ respond: ({ path }) => {
    if (path === "/api/squads") return Response.json({ squads: ["Primary", "Relief"].map(name => ({
      id: name.toLowerCase(), workspace_id: workspace.id, name, mode: "leader_dispatch",
      leader_agent_id: activeAgent.id, created_by: aliceId, created_at: date, updated_at: date,
    })) });
    if (path === endpoint + "/activities") return Response.json({ activities: [
      activity(fileId, { from: squad("primary"), to: squad("relief") }),
      activity(newFileId, { from: squad("archived"), to: { type: "agent", id: "former-lead" },
        from_name: "Dispatch", to_name: "Runner", reason: "squad_archived" }),
      activity(aliceId, { from: squad("retired"), to: null, from_name: "Triage", reason: "squad_archived" }),
    ] });
  } });
  const timeline = within(await screen.findByRole("region", { name: t("issueActivityHeading") }));
  expect(await timeline.findByText(t("issueActivityAssignee", { actor: aliceName, from: "Primary", to: "Relief" }))).toBeTruthy();
  expect(timeline.getByText(/Dispatch.*原队长.*Runner/u)).toBeTruthy();
  expect(timeline.getByText(/归档.*Triage.*未指派/u)).toBeTruthy();
});

test.each([
  { role: "member", creator: { type: "member", id: "different" }, allowed: false },
  { role: "member", creator: { type: "agent", id: me.user.id }, allowed: false },
  { role: "member", creator: { type: "member", id: me.user.id }, allowed: true },
  { role: "owner", creator: actor, allowed: true },
  { role: "admin", creator: actor, allowed: true },
] as const)("issue delete visibility for $role with creator $creator", async ({ role, creator, allowed }) => {
  mount({ role, creator, respond: ({ method }) => method === "DELETE" ? failure("forbidden", 403) : undefined });
  await screen.findByRole("heading", { level: 1 });
  fireEvent.click(await getButton(t("issueMoreActions")));
  const remove = screen.queryByRole("menuitem", { name: t("issueDelete") });
  expect(!!remove).toBe(allowed);
  if (remove) {
    fireEvent.click(remove);
    click(t("issueConfirmDelete"));
    expect(await screen.findByText(t("errorForbidden"))).toBeTruthy();
  }
});

test("assignee and project use exact single-field patches", async () => {
  const { writes } = mount();
  await selectProperty(t("issueAssignee"), "Bob");
  await waitFor(() => expect(writes[0]?.body).toEqual({ assignee: { type: "member", id: "bob" } }));
  await selectProperty(t("projects"), t("issueNoProject"));
  await waitFor(() => expect(writes.map(write => write.body)).toEqual([
    { assignee: { type: "member", id: "bob" } }, { project_id: null },
  ]));
});

test.each(["status", "priority", "date"] as const)("a pending %s shows the submitted value then rolls back on failure", async kind => {
  let finish!: (response: Response) => void;
  const response = new Promise<Response>(resolve => { finish = resolve; });
  const { writes } = mount({ respond: ({ method }) => method === "PATCH" ? response : undefined });
  const options = {
    status: { name: t("issueStatus"), stored: t("statusTodo"), chosen: t("statusDone") },
    priority: { name: t("projectPriority"), stored: t("projectPriorityNone"), chosen: t("projectPriorityHigh") },
    date: { name: t("projectStartDate"), stored: "", chosen: "2026-12-01" },
  };
  const { name, stored, chosen } = options[kind];
  if (kind === "date" || kind === "priority") {
    await openAddMenu(t("issueAddProperty"), kind === "date" ? t("issueDates") : name);
  }
  const control = kind === "date" ? await screen.findByLabelText<HTMLInputElement>(name) : await getButton(name);
  const value = () => control instanceof HTMLInputElement ? control.value : control.textContent;
  if (kind === "date") {
    control.focus();
    fill(name, chosen);
  } else if (kind === "priority") {
    fireEvent.click(await screen.findByRole("menuitemradio", { name: chosen }));
  } else {
    await selectProperty(name, chosen);
  }
  if (kind === "status") {
    await screen.findByRole("dialog", { name: t("issueConfirmMove") });
    click(t("issueConfirmMove"));
  }
  if (kind === "date") fireEvent.keyDown(control, { key: "Enter" });
  await waitFor(() => expect(writes).toHaveLength(1));
  expect(value()).toBe(chosen);
  expect(control.getAttribute("aria-busy")).toBe("true");
  if (kind === "date") {
    expect(document.activeElement).toBe(control);
    fireEvent.keyDown(control, { key: "Escape" });
    expect(value()).toBe(chosen);
  }
  finish(failure("forbidden", 403));
  expect(await screen.findByText(t("errorForbidden"))).toBeTruthy();
  expect(value()).toBe(stored);
});

test("mention picker exposes a filtered listbox to the editor and Escape keeps the draft", async () => {
  mount();
  await waitFor(() => expect(screen.getByRole("button", { name: t("issueOwnerLabel") })).toHaveProperty("disabled", false));
  const editor = screen.getByLabelText(t("issueCommentBody"));
  fireEvent.change(editor, { target: { value: "@bo", selectionStart: 3, selectionEnd: 3 } });
  const list = await screen.findByRole("listbox", { name: t("mentionActors") });
  expect(within(list).getAllByRole("option").map(option => option.textContent)).toEqual([`Bob${t("mentionMember")}`]);
  expect(editor.getAttribute("aria-controls")).toBe(list.id);
  expect(editor.getAttribute("aria-activedescendant")).toBe(within(list).getByRole("option").id);
  expect(screen.getByText(t("mentionCount", { count: 1 })).getAttribute("role")).toBe("status");
  fireEvent.keyDown(editor, { key: "Escape" });
  expect(editor.getAttribute("aria-activedescendant")).toBeNull();
  expect(screen.queryByRole("listbox")).toBeNull();
  expect(screen.getByDisplayValue("@bo")).toBe(editor);
});

test("a member can manage their own comment and its edit form omits file uploads", async () => {
  mount({ role: "member", comments: [comment({ author: { type: "member", id: me.user.id } })] });
  const article = (await screen.findByText("Initial comment")).closest("article");
  if (!article) throw Error("Comment article is missing");
  fireEvent.click(within(article).getByRole("button", { name: t("commentMoreActions") }));
  expect(await screen.findByRole("menuitem", { name: t("issueDeleteComment") })).toBeTruthy();
  fireEvent.click(screen.getByRole("menuitem", { name: t("issueEditComment") }));
  expect(within(article).getByLabelText(t("issueEditCommentBody"))).toBeTruthy();
  expect(within(article).queryByLabelText(t("issueAttachFiles"))).toBeNull();
});

test("a failed upload cleanup leaves the comment ready to send without the removed attachment", async () => {
  const { writes } = mount({ respond: ({ method }) => method === "DELETE" ? failure("forbidden", 403) : undefined });
  await getButton(t("issueSend"));
  fill(t("issueCommentBody"), "Draft");
  fireEvent.change(screen.getByLabelText(t("issueAttachFiles")), { target: { files: [new File(["x"], upload.filename)] } });
  FakeUpload.last.finish(201, upload);
  await screen.findByDisplayValue(/!\[Photo.png\]/);
  click(t("issueRemoveNamedAttachment", { name: upload.filename }));
  await screen.findByDisplayValue("Draft");
  expect(screen.queryByText(t("errorForbidden"))).toBeNull();
  click(t("issueSend"));
  await waitFor(() => expect(writes.map(write => write.body)).toEqual([
    undefined,
    { body: "Draft", attachment_ids: [], client_op_id: expect.any(String) },
  ]));
});

test("two comments with footnotes produce no duplicate IDs and user headings are demoted", async () => {
  const body = (title: string) => `# ${title}\n\nA note[^1]\n\n[^1]: Detail\n\n###### Small heading`;
  mount({ comments: [comment({ body: body("First") }), comment({ id: "second", body: body("Second") })] });
  expect(await screen.findByRole("heading", { name: "First", level: 3 })).toBeTruthy();
  expect(screen.getByRole("heading", { name: "Second", level: 3 })).toBeTruthy();
  expect(screen.getAllByRole("heading", { name: "Small heading", level: 6 })).toHaveLength(2);
  expect(screen.getAllByText("A note[^1]")).toHaveLength(2);
  expect(screen.getAllByText("[^1]: Detail")).toHaveLength(2);
  expect(screen.getAllByRole("heading", { level: 1 })).toHaveLength(1);
  const ids = Array.from(document.querySelectorAll("[id]"), node => node.id);
  expect(new Set(ids).size).toBe(ids.length);
});

test.each([
  { code: "pin_limit", message: t("errorPinLimit"), refreshes: 0 },
  { code: "already_pinned", message: t("errorAlreadyPinned"), refreshes: 1 },
])("pin error $code remains visible with $refreshes pins refreshes", async ({ code, message, refreshes }) => {
  let reads = 0;
  mount({ respond: ({ path, method }) => {
    if (path !== "/api/pins") return;
    if (method === "POST") return failure(code, 409);
    reads++;
    return Response.json({ pins: [] });
  } });
  fireEvent.click(await getButton(t("issueMoreActions")));
  const pin = await screen.findByRole("menuitem", { name: t("issueActionPinToSidebar") });
  await waitFor(() => expect((pin as HTMLButtonElement).disabled).toBe(false));
  const initialReads = reads;
  fireEvent.click(pin);
  expect((await screen.findByText(message)).closest('[role="alert"]')).toBeTruthy();
  expect(reads - initialReads).toBe(refreshes);
});

test("unresolved parents show loading then a fallback with no raw IDs", async () => {
  const parentId = remoteFile.id;
  let finish!: (response: Response) => void;
  const response = new Promise<Response>(resolve => { finish = resolve; });
  const { writes } = mount({ respond: ({ path }) => {
    if (path === "/api/issues/ACM-12") return Response.json({ ...parent, parent_id: parentId, attachments: [] });
    if (path === "/api/issues/" + parentId) return response;
    if (path === endpoint + "/activities") return Response.json({ activities: [{
      id: newFileId, issue_id: parent.id, actor, action: "parent_changed", details: { from: null, to: parentId },
      created_at: "2026-11-28T00:00:00Z",
    }] });
  } });
  await openAddMenu(t("issueAddRelation"), t("issueParent"));
  const field = await screen.findByLabelText(t("issueParent")) as HTMLInputElement;
  expect(field.value).toBe("");
  expect(field.placeholder).toBe(t("loading"));
  const form = field.closest("form");
  if (!form) throw Error("Parent form is missing");
  await act(async () => { fireEvent.submit(form); });
  await act(async () => {
    fill(t("issueParent"), "A");
    fill(t("issueParent"), "");
    fireEvent.blur(field);
  });
  expect(screen.queryByRole("button", { name: t("issueClearParent") })).toBeNull();
  expect(writes).toHaveLength(0);
  expect(await screen.findByText(text => text.includes(t("loading")) && text.includes(aliceName))).toBeTruthy();
  expect(screen.queryByText(t("issueUnknownParent"), { exact: false })).toBeNull();
  await act(async () => finish(failure("not_found", 404)));
  await waitFor(() => expect(field.placeholder).toBe(t("issueUnknownParent")));
  expect(await screen.findByText(text => text.includes(t("issueUnknownParent")) && text.includes(aliceName))).toBeTruthy();
  expect(screen.queryByDisplayValue(parentId)).toBeNull();
});

test.each([
  { truncated: false, label: t("workflowFormerMember") },
  { truncated: true, label: t("issueMemberUnavailable") },
])("sub-issue assignee falls back to $label when members truncated is $truncated", async ({ truncated, label }) => {
  mount({ respond: ({ path }) => {
    if (path === "/api/members") {
      return Response.json({ members: [] }, { headers: { "X-Baton-Truncated": String(truncated) } });
    }
    if (path === endpoint + "/children") return Response.json({ issues: [issue(13, "done", { assignee: actor })] });
  } });
  const children = within(await screen.findByRole("region", { name: t("issueChildren") }));
  const row = within(await children.findByRole("listitem"));
  expect(await row.findByText(text => text.endsWith(label))).toBeTruthy();
});

test("a truncated files panel shows a note and a truncated member list keeps names neutral", async () => {
  const headers = { "X-Baton-Truncated": "true" };
  mount({ comments: [comment({ body: `[@Missing](mention://member/${aliceId})` })], respond: ({ path }) => {
    if (path === "/api/members") return Response.json({ members: [] }, { headers });
    if (path.endsWith("/attachments")) return Response.json({ attachments: [] }, { headers });
  } });
  await screen.findByText(t("issueFilesTruncated"));
  const thread = screen.getByRole("article");
  expect(within(thread).getAllByText(t("issueMemberUnavailable"))).toHaveLength(2);
  expect(within(thread).queryByText("@Missing")).toBeNull();
});

test("issue details show historical agents and let users replace an archived assignee with an active agent", async () => {
  const archivedLabel = t("agentArchivedName", { name: archivedAgent.name });
  const archivedActor = { type: "agent", id: archivedAgent.id };
  const activeActor = { type: "agent", id: activeAgent.id };
  const { writes } = mount({
    creator: activeActor, assignee: archivedActor, comments: [comment({ author: archivedActor })],
    respond: ({ path }) => {
      if (path === "/api/agents") return Response.json({
        agents: [activeAgent, archivedAgent, { ...archivedAgent, id: "another-archived", name: "Unavailable Bot" }],
      });
      if (path === endpoint + "/children") return Response.json({ issues: [issue(13, "todo", { assignee: archivedActor })] });
      if (path === endpoint + "/activities") return Response.json({ activities: [
        { id: "12345678-dddd-4ddd-addd-123456789abc", issue_id: parent.id, action: "created", actor: archivedActor,
          created_at: "2026-11-27T00:00:01Z", details: {} },
      ] });
    },
  });
  expect(await screen.findByText(t("issueCreatedBy", { name: activeAgent.name }))).toBeTruthy();
  expect((await getButton(t("issueAssignee"))).textContent).toContain(archivedLabel);
  expect(await screen.findByText(t("issueActivityCreated", { actor: archivedLabel }))).toBeTruthy();
  const children = within(screen.getByRole("region", { name: t("issueChildren") }));
  expect(await children.findByText(text => text.endsWith(archivedLabel))).toBeTruthy();

  const picker = await openProperty(t("issueAssignee"));
  const archived = picker.getByRole("menuitemradio", { name: archivedLabel });
  expect(archived.getAttribute("aria-checked")).toBe("true");
  expect(archived).toHaveProperty("disabled", true);
  expect(picker.queryByRole("menuitemradio", { name: /Unavailable Bot/u })).toBeNull();
  fireEvent.click(picker.getByRole("menuitemradio", { name: activeAgent.name }));
  await screen.findByRole("dialog", { name: `指派后 ${activeAgent.name} 会立即开始` });
  click("指派并开始");
  await waitFor(() => expect(writes).toEqual([
    { path: endpoint, method: "PATCH", body: { assignee: activeActor } },
  ]));
  expect((await openProperty(t("issueAssignee"))).queryByRole("menuitemradio", { name: archivedLabel })).toBeNull();
});

test("timeline run cards show details, include older active runs, and refresh loaded pages", async () => {
  const at = (seconds: string) => `2026-11-27T00:00:${seconds}Z`;
  const run = (id: string, status: string, created_at: string) => ({
    id, status, created_at, updated_at: created_at, workspace_id: workspace.id, agent_id: archivedAgent.id,
    issue_id: parent.id, runtime_id: null, trigger_kind: "assign", triggered_by_type: "member", triggered_by_id: aliceId,
    attempt: 1, retry_of_run_id: null, failure_kind: "", failure_message: "", claimed_at: null, started_at: null,
    finished_at: null, last_heartbeat_at: null,
  });
  let running = run("active", "running", at("55"));
  const failed = { ...run("failed", "failed", at("57")), failure_message: "Lost connection", evidence: "check_failed" };
  const completed = run("completed", "completed", at("56"));
  const older = run("older", "completed", at("54"));
  const inserted = run("inserted", "completed", at("59"));
  let insertion = false;
  const cursors: (string | null)[] = [];
  const statuses = new Set<string>();
  const { writes, client } = mount({
    comments: [{ ...comment({ body: "Discussion between runs" }), created_at: at("56") }],
    respond: ({ path, method }, search) => {
      if (path === "/api/agents") return Response.json({ agents: [archivedAgent] });
      if (path === endpoint + "/runs") {
        const status = search.get("status");
        if (status) {
          statuses.add(status);
          return Response.json({ runs: running.status === status ? [running] : [], next_cursor: null });
        }
        const cursor = search.get("cursor");
        cursors.push(cursor);
        const rows = insertion ? [inserted, failed, completed, running, older] : [failed, completed, running, older];
        return Response.json(cursor
          ? { runs: rows.slice(rows.findIndex(row => row.id === cursor) + 1), next_cursor: null }
          : { runs: rows.slice(0, 2), next_cursor: rows[1]?.id });
      }
      if (path === "/api/runs/active/cancel" && method === "POST") {
        running = { ...running, status: "cancelled" };
        return Response.json(running);
      }
      if (path === endpoint + "/activities") return Response.json({ activities: [{
        id: "12345678-dddd-4ddd-addd-123456789abc", issue_id: parent.id, action: "status_changed", actor,
        created_at: at("58"), details: { from: "doing", to: "todo", reason: "run_failed" },
      }] });
    },
  });
  const timeline = within(await screen.findByRole("region", { name: t("issueActivityHeading") }));
  const links = () => timeline.getAllByRole("link", { name: t("runViewLogs") });
  const runIds = () => links().map(link => link.getAttribute("href")?.split("/").at(-1));
  await timeline.findByRole("button", { name: t("runStop") });
  expect(statuses).toEqual(new Set(["claimed", "queued", "running"]));
  expect(runIds()).toEqual(["active", "completed", "failed"]);
  expect(screen.getAllByRole("link", { name: t("runViewLogs") })).toEqual(links());
  const discussion = timeline.getByText("Discussion between runs");
  const [activeLink, , failedLink] = links();
  expect(activeLink?.compareDocumentPosition(discussion)).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
  expect(failedLink?.compareDocumentPosition(discussion)).toBe(Node.DOCUMENT_POSITION_PRECEDING);
  expect(timeline.getByText(t("runFailedRollback", { to: t("statusTodo") }))).toBeTruthy();

  const failedCard = within(failedLink!.closest("li")!);
  expect(failedCard.getByText(t("runFailed"))).toBeTruthy();
  expect(await failedCard.findByText(t("agentArchivedName", { name: archivedAgent.name }))).toBeTruthy();
  expect(failedCard.getByText(t("runTriggerAssign"))).toBeTruthy();
  expect(failedCard.getByText(t("runAttempt", { number: 1 }))).toBeTruthy();
  expect(failedCard.getByText("Lost connection")).toBeTruthy();
  expect(failedCard.getByText(t("runEvidenceCheckFailed"))).toBeTruthy();
  expect(failedCard.queryByRole("button", { name: t("runStop") })).toBeNull();

  fireEvent.click(timeline.getByRole("button", { name: t("runLoadMore") }));
  await waitFor(() => expect(runIds()).toEqual(["older", "active", "completed", "failed"]));
  expect(cursors).toEqual([null, "completed"]);
  expect(timeline.queryByRole("button", { name: t("runLoadMore") })).toBeNull();

  insertion = true;
  act(() => applyRealtimeEvents(client, workspace.id, [{
    type: "run:changed", workspace_id: workspace.id, actor: null, payload: { id: inserted.id, issue_id: parent.id },
  }]));
  await waitFor(() => expect(runIds()).toEqual(["older", "active", "completed", "failed", "inserted"]));
  expect(cursors).toEqual([null, "completed", null, "failed"]);
  expect(timeline.queryByRole("button", { name: t("runLoadMore") })).toBeNull();

  fireEvent.click(timeline.getByRole("button", { name: t("runStop") }));
  await waitFor(() => expect(timeline.queryByRole("button", { name: t("runStop") })).toBeNull());
  expect(writes.map(write => write.path)).toEqual(["/api/runs/active/cancel"]);
  const stopped = within(activeLink!.closest("li")!);
  expect(stopped.getByText(t("runCancelled"))).toBeTruthy();
  expect(runIds()).toEqual(["older", "active", "completed", "failed", "inserted"]);
});

test("a timeline run card shows its delivered branch only when one is set", async () => {
  const run = (id: string, branch_name?: string) => ({
    id, status: "completed", created_at: "2026-11-27T00:00:50Z", updated_at: "2026-11-27T00:00:50Z", workspace_id: workspace.id,
    agent_id: archivedAgent.id, issue_id: parent.id, runtime_id: null, trigger_kind: "assign", triggered_by_type: "member",
    triggered_by_id: aliceId, attempt: 1, retry_of_run_id: null, failure_kind: "", failure_message: "", claimed_at: null,
    started_at: null, finished_at: null, last_heartbeat_at: null, ...(branch_name === undefined ? {} : { branch_name }),
  });
  mount({
    respond: ({ path }, search) => {
      if (path === "/api/agents") return Response.json({ agents: [archivedAgent] });
      if (path === endpoint + "/runs") return Response.json(search.get("status")
        ? { runs: [], next_cursor: null }
        : { runs: [run("delivered", "baton/fix-login"), run("plain")], next_cursor: null });
    },
  });
  const timeline = within(await screen.findByRole("region", { name: t("issueActivityHeading") }));
  const card = (id: string) => within(timeline.getAllByRole("link", { name: t("runViewLogs") })
    .find(link => link.getAttribute("href")?.endsWith(`/${id}`))!.closest("li")!);
  await waitFor(() => expect(timeline.getAllByRole("link", { name: t("runViewLogs") })).toHaveLength(2));
  const delivered = card("delivered");
  expect(delivered.getByText(t("runBranch"))).toBeTruthy();
  expect(delivered.getByText("baton/fix-login").tagName).toBe("CODE");
  expect(card("plain").queryByText(t("runBranch"))).toBeNull();
});

test("the timeline jump button scrolls to the comment composer at the end", async () => {
  mount();
  const timeline = await screen.findByRole("region", { name: t("issueActivityHeading") });
  const scroll = vi.fn();
  timeline.scrollIntoView = scroll;

  const composer = within(timeline).getByRole("textbox", { name: t("issueCommentBody") }) as HTMLTextAreaElement;
  expect(composer.rows).toBe(2);
  fireEvent.click(within(timeline).getByRole("button", { name: t("issueJumpToBottom") }));
  expect(scroll).toHaveBeenCalledWith({ block: "end" });

  // Inline reply stays non-compact (rows=3).
  fireEvent.click(await within(timeline).findByRole("button", { name: t("issueReply") }));
  const replyComposer = within(timeline).getByRole("textbox", { name: t("issueReplyBody") }) as HTMLTextAreaElement;
  expect(replyComposer.rows).toBe(3);
});

test("sub-issues render an avatar for assigned children and skip it when unassigned", async () => {
  mount({
    respond: ({ path }) => {
      if (path === "/api/agents") return Response.json({ agents: [activeAgent] });
      if (path === endpoint + "/children") {
        return Response.json({
          issues: [
            issue(13, "done", { assignee: { type: "agent", id: activeAgent.id } }),
            issue(14, "todo"),
          ],
        });
      }
    },
  });

  const subIssues = await screen.findByRole("region", { name: t("issueChildren") });
  const rows = await within(subIssues).findAllByRole("listitem");
  expect(rows).toHaveLength(2);
  expect(rows[0]?.querySelector("[data-avatar-source]")).not.toBeNull();
  expect(within(rows[0]!).getByText(activeAgent.name)).toBeTruthy();
  expect(rows[1]?.querySelector("[data-avatar-source]")).toBeNull();
  expect(within(rows[1]!).getByText(t("issueUnassigned"))).toBeTruthy();
});

test("the labels picker toggles labels with a single label_ids patch and reflects the saved issue", async () => {
  const bug = { id: "bug", name: "Bug", color: "#ef4444" };
  const { writes } = mount({
    respond: ({ method, path, body }) => method === "PATCH" && path === endpoint && body && typeof body === "object" && "label_ids" in body
      ? Response.json({ ...parent, revision: 2, attachments: [], labels: (body.label_ids as string[]).includes("bug") ? [bug] : [] })
      : undefined,
  });
  await openAddMenu(t("issueAddProperty"), t("labels"));
  const bugToggle = await screen.findByRole<HTMLButtonElement>("menuitemcheckbox", { name: "Bug" });
  expect(bugToggle.getAttribute("aria-checked")).toBe("false");
  fireEvent.click(bugToggle);
  await waitFor(() => expect(writes.at(-1)).toEqual({ path: endpoint, method: "PATCH", body: { label_ids: ["bug"] } }));
  await waitFor(() => expect(bugToggle.disabled).toBe(false));
  expect(bugToggle.getAttribute("aria-checked")).toBe("true");
  fireEvent.click(bugToggle);
  await waitFor(() => expect(writes.at(-1)?.body).toEqual({ label_ids: [] }));
  await waitFor(() => expect(screen.queryByRole("button", { name: t("labels") })).toBeNull());
});

test("the dependency sidebar links both directions and adds or removes blockers", async () => {
  let waiting = [{ id: "blocker", identifier: "ACM-4", title: "Cancelled work", status_key: "cancelled", state: "cancelled" }];
  const { writes } = mount({
    respond: ({ path, method }) => {
      if (path === endpoint + "/dependencies") {
        if (method === "POST") {
          waiting.push({ id: "more", identifier: "ACM-5", title: "More work", status_key: "todo", state: "waiting" });
          return new Response(null, { status: 204 });
        }
        return Response.json({
          waiting_on: waiting, blocking: [{ id: "dependent", identifier: "ACM-6", title: "Follow-on", status_key: "todo", state: "waiting" }],
        });
      }
      if (path === endpoint + "/dependencies/blocker" && method === "DELETE") {
        waiting = waiting.filter(item => item.id !== "blocker");
        return new Response(null, { status: 204 });
      }
    },
  });
  const section = await screen.findByRole("region", { name: t("issueDependencies") });
  expect(await within(section).findByRole("link", { name: "ACM-4 Cancelled work" })).toBeTruthy();
  expect(within(section).getByText(t("issueDependencyCancelled"))).toBeTruthy();
  expect(screen.getByRole("link", { name: "ACM-6 Follow-on" }).getAttribute("href")).toBe("/acme-inc/issues/ACM-6");
  await openAddMenu(t("issueAddRelation"), t("issueRelationWait"));
  fill(t("issueDependencyIdentifier"), "ACM-5");
  click(t("issueDependencyAdd"));
  expect(await within(section).findByRole("link", { name: "ACM-5 More work" })).toBeTruthy();
  const remove = within(section).getByRole<HTMLButtonElement>("button", { name: t("issueDependencyRemoveNamed", { issue: "ACM-4" }) });
  await waitFor(() => expect(remove.disabled).toBe(false));
  fireEvent.click(remove);
  await waitFor(() => expect(within(section).queryByRole("link", { name: "ACM-4 Cancelled work" })).toBeNull());
  expect(writes).toEqual([
    { path: endpoint + "/dependencies", method: "POST", body: { blocker: "ACM-5" } },
    { path: endpoint + "/dependencies/blocker", method: "DELETE", body: undefined },
  ]);
});

test("Relations creates and removes an outgoing dependency by writing the waiting issue", async () => {
  const dependent = { id: "dependent", identifier: "ACM-6", title: "Follow-on", status_key: "todo", state: "waiting" };
  let blocking: (typeof dependent)[] = [];
  const { writes } = mount({
    respond: ({ path, method }) => {
      if (path === endpoint + "/dependencies") return Response.json({ waiting_on: [], blocking });
      if (path === "/api/issues/ACM-6/dependencies" && method === "POST") {
        blocking = [dependent];
        return new Response(null, { status: 204 });
      }
      if (path === "/api/issues/dependent/dependencies/" + parent.id && method === "DELETE") {
        blocking = [];
        return new Response(null, { status: 204 });
      }
    },
  });
  const section = within(await screen.findByRole("region", { name: t("issueRelations") }));
  fireEvent.click(section.getByRole("button", { name: t("issueAddRelation") }));
  expect(section.getByRole("menuitem", { name: "等待其他任务" })).toBeTruthy();
  expect(section.getByRole("menuitem", { name: "标记为重复（此任务将取消）" })).toBeTruthy();
  fireEvent.click(section.getByRole("menuitem", { name: "阻塞其他任务" }));
  fireEvent.change(section.getByLabelText("受阻任务编号"), { target: { value: "ACM-6" } });
  fireEvent.click(section.getByRole("button", { name: "添加受阻任务" }));
  await section.findByRole("link", { name: "ACM-6 Follow-on" });
  const remove = section.getByRole<HTMLButtonElement>("button", { name: "解除对 ACM-6 的阻塞" });
  await waitFor(() => expect(remove.disabled).toBe(false));
  fireEvent.click(remove);
  await waitFor(() => expect(section.queryByRole("link", { name: "ACM-6 Follow-on" })).toBeNull());
  expect(writes).toEqual([
    { path: "/api/issues/ACM-6/dependencies", method: "POST", body: { blocker: parent.id } },
    { path: "/api/issues/dependent/dependencies/" + parent.id, method: "DELETE", body: undefined },
  ]);
});

test("shows workload in the assignee picker and renders partial issue usage", async () => {
  mount({ respond: ({ path }) => {
    if (path === "/api/agents") return Response.json({ agents: [activeAgent] });
    if (path === "/api/agents/workload") {
      return Response.json({ agents: [{ agent_id: activeAgent.id, online: false, queued: 2, running: 1 }] });
    }
    if (path === endpoint + "/usage") {
      const totals = { run_count: 3, retry_count: 1, input_tokens: 1000, output_tokens: 20, cache_read_tokens: 4,
        cache_write_tokens: 2, total_tokens: 1026, cost_usd: 0, cost_missing_runs: 2 };
      return Response.json({ totals, by_agent: [{ ...totals, total_tokens: 24, cost_missing_runs: 1, agent_id: activeAgent.id }] });
    }
  } });
  const assignee = await openProperty(t("issueAssignee"));
  expect(await assignee.findByRole("menuitemradio", { name: /离线.*排队 2.*执行中 1/ })).toBeTruthy();
  const logs = within(await screen.findByRole("region", { name: t("runLogs") }));
  expect(logs.queryByRole("region", { name: t("issueUsageHeading") })).toBeNull();
  fireEvent.click(logs.getByRole("button", { name: t("issueRunUsage") }));
  const usage = within(await logs.findByRole("region", { name: t("issueUsageHeading") }));
  expect(await usage.findByText("2 次运行未上报费用")).toBeTruthy();
  expect(usage.getByText("1,026")).toBeTruthy();
  expect(usage.getAllByText("$0.0000（部分）")).toHaveLength(2);
});

test("shows a held prerequisite beside the composer before any run exists", async () => {
  mount({ respond: ({ path }) => {
    if (path === `/api/issues/${parent.identifier}` || path === endpoint) {
      return Response.json({ ...parent, assignee: { type: "agent", id: activeAgent.id }, wait_reason: "prerequisites" });
    }
  } });
  expect(await screen.findByText(t("issueCurrentRun"))).toBeTruthy();
  expect(screen.getByText(t("runWaitPrerequisites"))).toBeTruthy();
});

test("renders Draft PR external links on timeline runs and human review rounds, plus squad handoff timeline descriptions", async () => {
  const prUrl = "https://github.com/acme/baton/pull/99";
  const checkerAgent = { ...activeAgent, id: "agent-checker", name: "Checker Bot" };
  mount({
    respond: ({ path }, search) => {
      if (path === "/api/agents") return Response.json({ agents: [activeAgent, checkerAgent] });
      if (path === endpoint + "/runs") {
        return Response.json(search.get("status")
          ? { runs: [], next_cursor: null }
          : {
            runs: [{
              id: "run-ship",
              workspace_id: workspace.id,
              issue_id: parent.id,
              agent_id: activeAgent.id,
              runtime_id: null,
              trigger_kind: "squad_review",
              triggered_by_type: "agent",
              triggered_by_id: activeAgent.id,
              status: "completed",
              attempt: 1,
              retry_of_run_id: null,
              failure_kind: "",
              failure_message: "",
              branch_name: "baton/ACM-1",
              pr_url: prUrl,
              evidence: "self_reported",
              claimed_at: null,
              started_at: null,
              finished_at: null,
              last_heartbeat_at: null,
              created_at: "2026-11-27T00:00:50Z",
              updated_at: "2026-11-27T00:00:50Z",
            }],
            next_cursor: null,
          });
      }
      if (path === endpoint + "/reviews") {
        return Response.json({
          reviews: [{
            id: "rev-1",
            issue_id: parent.id,
            workflow_id: "custom",
            round_no: 1,
            status_key: "review",
            state: "pending",
            reviewer_id: aliceId,
            submitted_by_type: "agent",
            submitted_by_id: activeAgent.id,
            return_to_type: "agent",
            return_to_id: activeAgent.id,
            step_criteria: "",
            issue_criteria: "",
            delivery: "Implemented guardrails and Draft PR support.",
            source_comment_id: null,
            comment_revision: null,
            source_run_id: "run-ship",
            next_status_key: "done",
            back_status_key: "todo",
            decision_by: null,
            decision_reason: "",
            submitted_at: "2026-11-27T00:01:00Z",
            decided_at: null,
            invalidated_at: null,
          }],
        });
      }
      if (path === endpoint + "/activities") {
        return Response.json({
          activities: [{
            id: "00000000-0000-4000-8000-000000000099",
            issue_id: parent.id,
            actor: { type: "agent", id: activeAgent.id },
            action: "squad_handoff",
            details: {
              from_agent_id: activeAgent.id,
              to_type: "agent",
              to_id: checkerAgent.id,
              outcome: "maker_checker_review",
            },
            created_at: "2026-11-27T00:00:55Z",
          }],
        });
      }
    },
  });

  const activity = await screen.findByRole("region", { name: t("issueActivityHeading") });
  const reviewRegion = within(await within(activity).findByRole("region", { name: t("reviewTitle") }));
  expect(reviewRegion.getByText(t("reviewPending"))).toBeTruthy();
  expect(reviewRegion.queryByRole("link", { name: new RegExp(t("runViewDraftPr"), "u") })).toBeNull();
  fireEvent.click(reviewRegion.getByRole("button", { name: t("reviewTitle") }));
  const reviewPrLink = await reviewRegion.findByRole("link", { name: new RegExp(t("runViewDraftPr"), "u") });
  expect(reviewPrLink.getAttribute("href")).toBe(prUrl);
  expect(reviewPrLink.getAttribute("target")).toBe("_blank");
  expect(reviewPrLink.getAttribute("rel")).toBe("noopener noreferrer");
  expect(reviewRegion.getByText(t("runEvidenceSelfReported"))).toBeTruthy();

  const timeline = within(activity);
  const timelinePrLink = timeline.getAllByRole("link", { name: new RegExp(t("runViewDraftPr"), "u") })
    .find(link => link !== reviewPrLink);
  expect(timelinePrLink?.getAttribute("href")).toBe(prUrl);
  expect(timeline.getByText(t("runTriggerSquadReview"))).toBeTruthy();
  expect(timeline.getByText(t("squadHandoffOutcomeMakerCheckerReview"))).toBeTruthy();
  expect(timeline.getByText(t("squadHandoffTimelineMakerCheckerReview", {
    from: activeAgent.name,
    to: checkerAgent.name,
  }))).toBeTruthy();
});

test("IssueSidebar renders live Pull Requests with link/unlink, Quick Actions top 5 bar, and respects prSidebarEnabled=false", async () => {
  const prUrl = "https://github.com/acme/baton/pull/88";
  let prs = [{
    id: "pr-1",
    workspace_id: workspace.id,
    issue_id: parent.id,
    provider: "github",
    repo_full_name: "acme/baton",
    number: 88,
    title: "feat: sidebar PRs",
    url: prUrl,
    head_branch: "feat/pr-sidebar",
    state: "open",
    ci_status: "passed",
    additions: 120,
    deletions: 14,
    changed_files: 5,
    link_source: "manual",
    merged_at: null,
    created_at: date,
    updated_at: date,
  }];
  const quickActions = [
    { id: "qa-1", workspace_id: workspace.id, name: "Run QA", description: "Trigger QA", prompt: "Run QA", target_agent_id: null, target_squad_id: null, target_status_key: "review", use_count: 10, created_by: aliceId, created_at: date, updated_at: date },
    { id: "qa-2", workspace_id: workspace.id, name: "Sec Audit", description: "", prompt: "Audit", target_agent_id: null, target_squad_id: null, target_status_key: "", use_count: 8, created_by: aliceId, created_at: date, updated_at: date },
    { id: "qa-3", workspace_id: workspace.id, name: "Docs Sync", description: "", prompt: "Docs", target_agent_id: null, target_squad_id: null, target_status_key: "", use_count: 6, created_by: aliceId, created_at: date, updated_at: date },
    { id: "qa-4", workspace_id: workspace.id, name: "Perf Check", description: "", prompt: "Perf", target_agent_id: null, target_squad_id: null, target_status_key: "", use_count: 4, created_by: aliceId, created_at: date, updated_at: date },
    { id: "qa-5", workspace_id: workspace.id, name: "Release Prep", description: "", prompt: "Release", target_agent_id: null, target_squad_id: null, target_status_key: "", use_count: 2, created_by: aliceId, created_at: date, updated_at: date },
    { id: "qa-6", workspace_id: workspace.id, name: "Hidden Sixth", description: "", prompt: "Hidden", target_agent_id: null, target_squad_id: null, target_status_key: "", use_count: 1, created_by: aliceId, created_at: date, updated_at: date },
  ];

  const { writes, unmount } = mount({
    respond: ({ path, method, body }) => {
      if (path === "/api/workspace/code-settings" || path === "/api/code-settings") {
        return Response.json({
          code_settings: {
            pr_sidebar_enabled: true,
            auto_link_pr: true,
            add_co_authored_by: true,
            on_pr_merged_status_key: "done",
          },
        });
      }
      if (path === `${endpoint}/pull-requests` && method === "GET") {
        return Response.json({ pull_requests: prs });
      }
      if (path === `${endpoint}/pull-requests` && method === "POST") {
        const created = {
          ...prs[0]!,
          id: "pr-2",
          number: 99,
          title: "fix: second PR",
          url: (body as { url: string }).url,
          state: "draft",
          ci_status: "pending",
          additions: 5,
          deletions: 2,
        };
        prs = [...prs, created];
        return Response.json({ pull_request: created }, { status: 201 });
      }
      if (path === `${endpoint}/pull-requests/pr-1` && method === "DELETE") {
        prs = prs.filter(item => item.id !== "pr-1");
        return new Response(null, { status: 204 });
      }
      if (path === "/api/quick-actions" && method === "GET") {
        return Response.json({ quick_actions: quickActions });
      }
      if (path === `${endpoint}/quick-actions/qa-1/run` && method === "POST") {
        return Response.json({ comment_id: "cmt-qa", moved_status_key: "review" });
      }
    },
  });

  const prRegion = within(await screen.findByRole("region", { name: t("issuePrHeading") }));
  expect(await prRegion.findByText("GitHub")).toBeTruthy();
  const prLink = prRegion.getByRole("link", { name: /#88.*feat: sidebar PRs/u });
  expect(prLink.getAttribute("href")).toBe(prUrl);
  expect(prLink.getAttribute("target")).toBe("_blank");
  expect(prRegion.getByText("+120")).toBeTruthy();
  expect(prRegion.getByText("-14")).toBeTruthy();
  expect(prRegion.getByText(t("issuePrCiPassed"))).toBeTruthy();

  // Link a new PR inline.
  await openAddMenu(t("issueAddRelation"), t("issuePrLinkButton"));
  fireEvent.change(prRegion.getByLabelText(t("issuePrUrlLabel")), { target: { value: "https://github.com/acme/baton/pull/99" } });
  fireEvent.click(prRegion.getByRole("button", { name: t("issuePrLinkSubmit") }));
  expect(await prRegion.findByText("fix: second PR")).toBeTruthy();

  // Unlink original PR.
  fireEvent.click(prRegion.getByRole("button", { name: t("issuePrUnlinkNamed", { title: "#88 feat: sidebar PRs" }) }));
  await waitFor(() => expect(prRegion.queryByText("feat: sidebar PRs")).toBeNull());

  // Quick actions renders top 5 sorted by use_count and triggers run mutation.
  const qaRegion = within(await screen.findByRole("region", { name: t("issueQuickActionsHeading") }));
  expect(qaRegion.getByRole("button", { name: "Run QA" })).toBeTruthy();
  expect(qaRegion.getByRole("button", { name: "Release Prep" })).toBeTruthy();
  expect(qaRegion.queryByRole("button", { name: "Hidden Sixth" })).toBeNull();
  fireEvent.click(qaRegion.getByRole("button", { name: "Run QA" }));
  expect(await qaRegion.findByText(t("issueQuickActionsMoved", { name: "Run QA", status: "review" }))).toBeTruthy();
  expect(writes).toContainEqual({ path: `${endpoint}/quick-actions/qa-1/run`, method: "POST", body: undefined });

  unmount();

  // Hides PR sidebar when pr_sidebar_enabled is false.
  mount({
    respond: ({ path }) => {
      if (path === "/api/workspace/code-settings" || path === "/api/code-settings") {
        return Response.json({
          code_settings: {
            pr_sidebar_enabled: false,
            auto_link_pr: false,
            add_co_authored_by: false,
            on_pr_merged_status_key: "",
          },
        });
      }
    },
  });
  await screen.findByRole("complementary", { name: t("issueFields") });
  await waitFor(() => expect(screen.queryByRole("region", { name: t("issuePrHeading") })).toBeNull());
});

test("IssuePage renders parent breadcrumb and sidebar link, and SubIssues pulses active sub-issues", async () => {
  const grandParent = { ...issue(1, "todo", { title: "Epic parent" }), id: "parent-epic" };
  const childRunning = issue(15, "in_progress", { title: "Parallel worker A" });
  const childDone = issue(16, "done", { title: "Finished worker B" });

  mount({
    respond: ({ path }) => {
      if (path === endpoint || path === `/api/issues/${parent.identifier}`) {
        return Response.json({ ...parent, parent_id: grandParent.id, attachments: [] });
      }
      if (path === `/api/issues/${grandParent.id}`) {
        return Response.json({ ...grandParent, attachments: [] });
      }
      if (path === `${endpoint}/children`) {
        return Response.json({ issues: [childRunning, childDone] });
      }
      if (path === "/api/runs") {
        return Response.json({ runs: [], next_cursor: null });
      }
    },
  });

  // Parent breadcrumb in header and direct link in sidebar.
  const headerParentLink = await screen.findByRole("link", { name: "ACM-1" });
  expect(headerParentLink.getAttribute("href")).toBe(`/${workspace.slug}/issues/ACM-1`);
  const sidebarParentLink = await screen.findByRole("link", { name: "ACM-1 Epic parent" });
  expect(sidebarParentLink.getAttribute("href")).toBe(`/${workspace.slug}/issues/ACM-1`);

  // Running pulse appears on in_progress sub-issue and not on done sub-issue.
  const runningRow = (await screen.findByText("Parallel worker A")).closest("li")!;
  const doneRow = screen.getByText("Finished worker B").closest("li")!;
  expect(runningRow.querySelector('[data-sub-issue-running="true"]')).toBeTruthy();
  expect(doneRow.querySelector('[data-sub-issue-running="true"]')).toBeNull();
});

test("IssueReviewPanel renders Markdown, localized custom statuses, unsaved criteria & reason hints, cancel permissions, and confirmation", async () => {
  const customStatuses = [
    { key: "todo", name: "Todo", category: "unstarted", position: 0, color: "#94a3b8", is_builtin: true },
    { key: "dev_work", name: "研发中", category: "started", position: 1, color: "#3b82f6", is_builtin: false },
    { key: "qa_gate", name: "QA 验收", category: "started", position: 2, color: "#f59e0b", is_builtin: false },
    { key: "done", name: "Done", category: "done", position: 3, color: "#10b981", is_builtin: true },
  ];
  const workflowWithGate = [{
    id: "custom",
    name: "Custom Flow",
    description: "",
    is_default: false,
    created_by: null,
    created_at: date,
    updated_at: date,
    steps: [
      { status_key: "todo", position: 0, handler: { type: "none", id: null }, instructions: "", next_status_key: "dev_work", back_status_key: null, effective_next_status_key: "dev_work", requires_review: false },
      { status_key: "dev_work", position: 1, handler: { type: "none", id: null }, instructions: "", next_status_key: "qa_gate", back_status_key: null, effective_next_status_key: "qa_gate", requires_review: false },
      { status_key: "qa_gate", position: 2, handler: actor, instructions: "", next_status_key: "done", back_status_key: null, effective_next_status_key: "done", requires_review: true },
      { status_key: "done", position: 3, handler: { type: "none", id: null }, instructions: "", next_status_key: null, back_status_key: null, effective_next_status_key: null, requires_review: false },
    ],
  }];

  const pendingRound = {
    id: "rev-md-1",
    issue_id: parent.id,
    workflow_id: "custom",
    round_no: 1,
    status_key: "qa_gate",
    state: "pending",
    reviewer_id: "alice",
    submitted_by_type: "member",
    submitted_by_id: "bob",
    return_to_type: "member",
    return_to_id: "bob",
    step_criteria: "**All tests must pass**",
    issue_criteria: "- [x] Verified edge cases",
    delivery: "Delivered `v0.7.0` with **full coverage**",
    source_comment_id: null,
    comment_revision: null,
    source_run_id: "run-qa",
    next_status_key: "done",
    back_status_key: null,
    decision_by: null,
    decision_reason: "",
    submitted_at: date,
    decided_at: null,
    invalidated_at: null,
  };

  // 1) Reviewer sees Markdown, custom status label "研发中" in return select, reason hint, unsaved criteria hint, and ConfirmDialog before cancel.
  const qaRun = {
    id: "run-qa", workspace_id: workspace.id, issue_id: parent.id, agent_id: activeAgent.id, runtime_id: null,
    trigger_kind: "assign", triggered_by_type: "member", triggered_by_id: "bob", status: "completed", attempt: 1,
    retry_of_run_id: null, failure_kind: "", failure_message: "", claimed_at: null, started_at: null,
    finished_at: date, last_heartbeat_at: null, created_at: date, updated_at: date, evidence: "no_change",
  };
  const { writes, unmount } = mount({
    respond: ({ path, method }, search) => {
      if (path === "/api/statuses") return Response.json({ statuses: customStatuses });
      if (path === "/api/workflows") return Response.json({ workflows: workflowWithGate });
      if (path === `${endpoint}/runs`) return Response.json({ runs: search.get("status") ? [] : [qaRun], next_cursor: null });
      if (path === `${endpoint}/reviews`) return Response.json({ reviews: [pendingRound] });
      if (path === `${endpoint}/reviews/rev-md-1/decision` && method === "POST") {
        return Response.json({ ...parent, status_key: "cancelled", attachments: [] });
      }
    },
  });

  const reviewRegion = within(await screen.findByRole("region", { name: t("reviewTitle") }));
  expect(reviewRegion.getByText(t("issueReviewAssignedToYou"))).toBeTruthy();
  fireEvent.click(reviewRegion.getByRole("button", { name: t("reviewTitle") }));
  expect((await reviewRegion.findByText("All tests must pass")).tagName).toBe("STRONG");
  expect(reviewRegion.getByText("full coverage").tagName).toBe("STRONG");
  expect(reviewRegion.getByText("v0.7.0").tagName).toBe("CODE");
  expect(await reviewRegion.findByText(t("runEvidenceNoChange"))).toBeTruthy();
  const approve = reviewRegion.getByRole("button", { name: t("reviewApprove") });
  const returnButton = reviewRegion.getByRole("button", { name: t("reviewReturn") });
  const reviewNote = reviewRegion.getByText(t("runEvidenceReviewNoChange"));
  expect(approve.parentElement?.textContent).toContain(t("runEvidenceReviewNoChange"));
  expect(reviewNote.className).toContain("basis-full");
  expect(Boolean(returnButton.compareDocumentPosition(reviewNote) & Node.DOCUMENT_POSITION_FOLLOWING)).toBe(true);

  // Custom status localized label in return-target select.
  const backSelect = reviewRegion.getByLabelText(t("reviewBack"));
  expect(within(backSelect).getByRole("option", { name: "研发中" })).toBeTruthy();

  // Empty reason hint is shown until reason is filled.
  expect(reviewRegion.getByText(t("reviewReasonHint"))).toBeTruthy();

  // Unsaved criteria hint appears when editing acceptance criteria.
  fireEvent.change(reviewRegion.getByLabelText(t("reviewTaskCriteria")), { target: { value: "New criteria" } });
  expect(reviewRegion.getByText(t("reviewCriteriaUnsavedHint"))).toBeTruthy();

  // Cancelling requires filling reason and confirming in ConfirmDialog.
  fireEvent.change(reviewRegion.getByLabelText(t("reviewReason")), { target: { value: "Superseded by new RFC" } });
  expect(reviewRegion.queryByText(t("reviewReasonHint"))).toBeNull();
  fireEvent.click(reviewRegion.getByRole("button", { name: t("reviewCancel") }));
  const confirmDialog = await screen.findByRole("dialog", { name: t("reviewCancelConfirmTitle") });
  expect(writes.filter(w => w.path.endsWith("/decision"))).toHaveLength(0);
  fireEvent.click(within(confirmDialog).getByRole("button", { name: t("reviewCancelConfirmAction") }));
  await waitFor(() => expect(writes).toContainEqual({
    path: `${endpoint}/reviews/rev-md-1/decision`,
    method: "POST",
    body: { state: "cancelled", reason: "Superseded by new RFC" },
  }));

  unmount();

  // 2) Unrelated plain member (not reviewer, not admin/owner, not creator) must NOT see reviewCancel button.
  mount({
    role: "member",
    creator: { type: "member", id: "bob" },
    respond: ({ path }) => {
      if (path === "/api/statuses") return Response.json({ statuses: customStatuses });
      if (path === "/api/workflows") return Response.json({ workflows: workflowWithGate });
      if (path === `${endpoint}/reviews`) {
        return Response.json({ reviews: [{ ...pendingRound, reviewer_id: "bob" }] });
      }
    },
  });

  const memberReviewRegion = within(await screen.findByRole("region", { name: t("reviewTitle") }));
  fireEvent.click(memberReviewRegion.getByRole("button", { name: t("reviewTitle") }));
  await memberReviewRegion.findByText("All tests must pass");
  expect(memberReviewRegion.queryByRole("button", { name: t("reviewCancel") })).toBeNull();
});
test("the timeline names each source still pending at run finish", async () => {
  mount({ respond: ({ path }) => {
    if (path === endpoint + "/activities") return Response.json({ activities: [{
      id: newFileId, issue_id: parent.id, actor, action: "sources_pending",
      created_at: "2026-11-28T00:00:00Z", details: { run_id: newFileId, identifiers: ["ACM-8", "ACM-9"] },
    }] });
  } });
  expect(await screen.findByText(t("issueActivitySourcesPending", { count: 2, sources: "ACM-8, ACM-9" }))).toBeTruthy();
});

test("the sidebar confirms starting the assignee when leaving backlog", async () => {
  const { writes } = mount({
    statusKey: "backlog",
    assignee: { type: "agent", id: activeAgent.id },
    respond: ({ path }) => path === "/api/agents" ? Response.json({ agents: [activeAgent] }) : undefined,
  });
  const status = await screen.findByLabelText(t("issueStatus"));
  await waitFor(() => expect(status).toHaveProperty("disabled", false));
  await selectProperty(t("issueStatus"), t("statusTodo"));
  const dialog = await screen.findByRole("dialog", { name: "现在开始处理？" });
  expect(within(dialog).getByText(`把这个任务移到 ${t("statusTodo")}；符合运行条件时 ${activeAgent.name} 会立即开始处理。`)).toBeTruthy();
  fireEvent.click(within(dialog).getByRole("button", { name: t("close") }));
  expect(status.textContent).toContain(t("statusBacklog"));
  expect(writes).toEqual([]);
  await selectProperty(t("issueStatus"), t("statusTodo"));
  fireEvent.click(await screen.findByRole("button", { name: "暂不开始" }));
  await waitFor(() => expect(writes).toEqual([{ path: endpoint, method: "PATCH", body: { status_key: "todo", defer_start: true } }]));
});

test("a quick action moving out of backlog waits for start confirmation", async () => {
  const { writes } = mount({
    statusKey: "backlog",
    assignee: { type: "agent", id: activeAgent.id },
    respond: ({ path, method }) => {
      if (path === "/api/agents") return Response.json({ agents: [activeAgent] });
      if (path === "/api/quick-actions") return Response.json({ quick_actions: [{
        id: "start-qa", workspace_id: workspace.id, name: "Run QA", prompt: "Please test", target_status_key: "todo",
        created_at: date, updated_at: date,
      }] });
      if (method === "POST" && path === endpoint + "/quick-actions/start-qa/run") {
        return Response.json({ comment_id: "new", moved_status_key: "todo" });
      }
    },
  });
  await waitFor(() => expect(screen.getByRole("button", { name: t("issueAssignee") }).textContent).toContain(activeAgent.name));
  fireEvent.click(await screen.findByRole("button", { name: "Run QA" }));
  const start = await screen.findByRole("dialog", { name: t("issueBacklogStartTitle") });
  expect(writes).toEqual([]);
  fireEvent.click(within(start).getByRole("button", { name: t("issueBacklogStart") }));
  await waitFor(() => expect(writes).toEqual([
    { path: endpoint + "/quick-actions/start-qa/run", method: "POST", body: undefined },
  ]));
});

test("backlog exit into a review step uses the delivery dialog", async () => {
  const { writes } = mount({
    statusKey: "backlog",
    assignee: { type: "agent", id: activeAgent.id },
    respond: ({ path }) => {
      if (path === "/api/agents") return Response.json({ agents: [activeAgent] });
      if (path === "/api/workflows") return Response.json({ workflows: [{
        id: "custom", name: "Review workflow", description: "", is_default: false,
        created_by: null, created_at: date, updated_at: date,
        steps: ["backlog", "todo", "review", "done"].map((status_key, position) => ({
          status_key, position, handler: status_key === "review" ? actor : { type: "none", id: null },
          requires_review: status_key === "review", instructions: "", next_status_key: null, back_status_key: null,
          effective_next_status_key: null,
        })),
      }] });
    },
  });
  const status = await screen.findByLabelText(t("issueStatus"));
  await waitFor(() => expect(status).toHaveProperty("disabled", false));
  await selectProperty(t("issueStatus"), "review");
  const delivery = await screen.findByRole("dialog", { name: t("reviewSubmit") });
  expect(screen.getAllByRole("dialog")).toEqual([delivery]);
  expect(within(delivery).getByRole("button", { name: t("reviewSubmit") })).toHaveProperty("disabled", true);
  expect(writes).toEqual([]);
});
