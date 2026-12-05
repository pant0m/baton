// @vitest-environment node
import { expect, test, vi } from "vitest";
import { ApiError, createApiClient, generateClientOpId, parseBusyRunConflict, type ApiClient, type UpdateIssueInput } from "../index";

const time = "2026-11-27T01:23:45Z";
const actor = { type: "member", id: "member" };
const attachment = { id: "file", filename: "notes.txt", content_type: "text/plain", size: 5,
  url: "/api/attachments/file", created_at: time };
const parsedAttachment = { id: "file", filename: "notes.txt", contentType: "text/plain", size: 5,
  url: "/api/attachments/file", createdAt: time };
const comment = {
  id: "comment", issue_id: "issue", root_id: "root", reply_to_id: "missing", author: { ...actor, type: "future" },
  body: "Note", is_note: true, mentions: [actor, { type: "issue", id: "related" }, { type: "future", id: "other" }], revision: 1, deleted: false,
  created_at: time, updated_at: time, attachments: [attachment],
};
const parsedComment = {
  id: "comment", issueId: "issue", rootId: "root", replyToId: "missing", author: { ...actor, type: "unknown" },
  body: "Note", isNote: true, mentions: [actor, { type: "issue", id: "related" }, { type: "unknown", id: "other" }], revision: 1, deleted: false,
  createdAt: time, updatedAt: time, attachments: [parsedAttachment],
  resolvedAt: null, resolvedBy: null, pinnedAt: null, pinnedBy: null, reactions: [], steering: [],
};
const issue = {
  id: "issue", number: 1, identifier: "BAT-1", title: "Issue", description: "", status_key: "todo", priority: "none",
  assignee: null, creator: actor, project_id: null, parent_id: null, start_date: null, due_date: null, position: 0,
  revision: 2, created_at: time, updated_at: time, sub_issue_count: 0, sub_issue_done_count: 0, attachments: [attachment],
};
const pin = { id: "pin", item_type: "project", item_id: "item", title: "Project", identifier: null,
  icon: "", position: 12, created_at: time };
const parsedPin = { id: "pin", itemType: "project", itemId: "item", title: "Project", identifier: null,
  icon: "", position: 12, createdAt: time };

const activityCases = [
  ["created", {}, {}],
  ["status_changed", { from: "todo", to: "review", reason: "workflow_switch", handoff: { ...actor, from: null } },
    { from: "todo", to: "review", reason: "workflow_switch", handoff: { ...actor, from: null } }],
  ["assignee_changed", { from: null, to: actor }, { from: null, to: actor }],
  ["assignee_changed", { from: actor, to: null, from_name: null, to_name: 7 }, { from: actor, to: null }],
  ["assignee_changed", { from: { type: "squad", id: "squad-1" }, to: { type: "agent", id: "agent-1" }, reason: "squad_archived", from_name: "Dispatch", to_name: "Runner" },
    { from: { type: "squad", id: "squad-1" }, to: { type: "agent", id: "agent-1" }, reason: "squad_archived", from_name: "Dispatch", to_name: "Runner" }],
  ["priority_changed", { from: "none", to: "future" }, { from: "none", to: "unknown" }],
  ["title_changed", { from: "A", to: "B" }, { from: "A", to: "B" }],
  ["description_changed", {}, {}],
  ["start_date_changed", { from: null, to: "2026-11-27" }, { from: null, to: "2026-11-27" }],
  ["due_date_changed", { from: "2026-11-27", to: null }, { from: "2026-11-27", to: null }],
  ["parent_changed", { from: null, to: "parent" }, { from: null, to: "parent" }],
  ["project_changed", { from: "project", to: null }, { from: "project", to: null }],
] as const;

const activity = { id: "63a17227-fce8-456a-84c3-e97cecc7e1b6", issue_id: "issue", actor, created_at: time };
const parsedActivity = { id: activity.id, issueId: "issue", actor, createdAt: time };

const requests: [string, (api: ApiClient) => Promise<unknown>, string, string, unknown, unknown, unknown][] = [
  ["list comments", api => api.listComments("issue?"), "GET", "/issues/issue%3F/comments", undefined,
    { comments: [comment, { ...comment, deleted: true, body: "", mentions: [], attachments: [] }] },
    { comments: [parsedComment, { ...parsedComment, deleted: true, body: "", mentions: [], attachments: [] }], truncated: true }],
  ["create comment", api => api.createComment("issue", { body: "Note", replyToId: "missing", attachmentIds: ["file"] }),
    "POST", "/issues/issue/comments", { body: "Note", reply_to_id: "missing", attachment_ids: ["file"] },
    { comment, triggered_runs: [], run_inputs: [] }, { comment: parsedComment, triggeredRuns: [], runInputs: [] }],
  ["edit comment", api => api.updateComment("comment", { body: "Note", revision: 1 }),
    "PATCH", "/comments/comment", { body: "Note", revision: 1 }, comment, parsedComment],
  ["delete comment", api => api.deleteComment("comment"), "DELETE", "/comments/comment", undefined, undefined, undefined],
  ["list activities", api => api.listActivities("issue"), "GET", "/issues/issue/activities", undefined, {
    activities: [...activityCases.map(([action, details]) => ({ ...activity, action, details })),
      { ...activity, action: "future", details: 123 }],
  }, {
    activities: [...activityCases.map(([action, , details]) => ({ ...parsedActivity, action, details })),
      { ...parsedActivity, action: "unknown", raw: { ...activity, action: "future", details: 123 } }], truncated: true,
  }],
  ["list attachments", api => api.listIssueAttachments("issue"), "GET", "/issues/issue/attachments", undefined,
    { attachments: [{ ...attachment, comment_id: null }, { ...attachment, comment_id: "comment" }] },
    { attachments: [{ ...parsedAttachment, commentId: null }, { ...parsedAttachment, commentId: "comment" }], truncated: true }],
  ["delete attachment", api => api.deleteAttachment("file"), "DELETE", "/attachments/file", undefined, undefined, undefined],
  ["list pins", api => api.listPins(), "GET", "/pins", undefined,
    { pins: [pin, { ...pin, item_type: "future", position: 3 }] },
    { pins: [{ ...parsedPin, itemType: "unknown", position: 3 }, parsedPin] }],
  ["create pin", api => api.createPin({ itemType: "project", itemId: "item" }), "POST", "/pins",
    { item_type: "project", item_id: "item" }, pin, parsedPin],
  ["delete pin", api => api.deletePin("project", "item"), "DELETE", "/pins/project/item", undefined, undefined, undefined],
  ["reorder pins", api => api.reorderPins(["pin"]), "PUT", "/pins/order", { ids: ["pin"] },
    { pins: [pin] }, { pins: [parsedPin] }],
];

test.each(requests)("%s maps the response and sends the expected request", async (_label, run, method, path, body, wire, data) => {
  const fetch = vi.fn<typeof globalThis.fetch>().mockResolvedValue(
    wire === undefined ? new Response(null, { status: 204 })
      : Response.json(wire, { headers: { "X-Baton-Truncated": "true" } }),
  );
  const api = createApiClient({ baseUrl: "https://baton.test", fetch });
  await expect(run(api)).resolves.toEqual(data);
  expect(fetch).toHaveBeenCalledExactlyOnceWith("https://baton.test/api" + path, expect.objectContaining({
    method, body: body === undefined ? undefined : JSON.stringify(body),
  }));
});

test("comment conflicts expose the current body and revision as parsed error details", async () => {
  const current = { body: "Latest", revision: 3 };
  const fetch = vi.fn<typeof globalThis.fetch>().mockResolvedValue(Response.json(
    { error: { code: "stale_revision", message: "Stale", current } }, { status: 409 },
  ));
  const api = createApiClient({ baseUrl: "", fetch });
  await expect(api.updateComment("comment", { body: "Draft", revision: 2 }))
    .rejects.toMatchObject({ status: 409, code: "stale_revision", details: { current } });
});

test("only issue details expose attachments and replacing them sends the revision", async () => {
  const fetch = vi.fn<typeof globalThis.fetch>()
    .mockResolvedValueOnce(Response.json(issue))
    .mockResolvedValueOnce(Response.json({ ...issue, attachments: undefined }))
    .mockResolvedValueOnce(Response.json(issue))
    .mockResolvedValueOnce(Response.json({ issues: [issue], next_cursor: null }))
    .mockResolvedValueOnce(Response.json({ issues: [issue] }))
    .mockResolvedValueOnce(Response.json({ ...issue, rebalanced: false }));
  const api = createApiClient({ baseUrl: "", fetch });
  const input: UpdateIssueInput = { descriptionAttachmentIds: [], revision: 1 };
  // @ts-expect-error Replacing description attachments requires a revision.
  const withoutRevision: UpdateIssueInput = { descriptionAttachmentIds: [] };
  void withoutRevision;

  await expect(api.getIssue("issue")).resolves.toMatchObject({ attachments: [parsedAttachment] });
  await expect(api.createIssue({ title: "Issue" })).resolves.toMatchObject({ attachments: [] });
  await expect(api.updateIssue("issue", input)).resolves.toMatchObject({ attachments: [parsedAttachment] });
  expect(fetch.mock.calls[2]?.[1]?.body).toBe(JSON.stringify({ description_attachment_ids: [], revision: 1 }));
  const list = await api.listIssues();
  expect(list.issues[0]).not.toHaveProperty("attachments");
  const children = await api.listChildren("parent");
  expect(children.issues[0]).not.toHaveProperty("attachments");
  const moved = await api.moveIssue("issue", { statusKey: "todo", beforeId: null, afterId: null });
  expect(moved).not.toHaveProperty("attachments");
});

class FakeUpload {
  static latest: FakeUpload;
  upload = { onprogress: vi.fn<(event: Pick<ProgressEvent, "loaded" | "total" | "lengthComputable">) => void>() };
  onload: (() => void) | null = null;
  onerror: (() => void) | null = null;
  onabort: (() => void) | null = null;
  status = 0;
  responseText = "";
  withCredentials = false;
  open = vi.fn();
  setRequestHeader = vi.fn();
  getResponseHeader = vi.fn(() => null);
  send = vi.fn<(form: FormData) => void>();
  abort = vi.fn(() => this.onabort?.());
  constructor() { FakeUpload.latest = this; }

  respond(status: number, body: unknown) {
    this.status = status;
    this.responseText = JSON.stringify(body);
    this.onload?.();
  }
}

function uploadApi() {
  return createApiClient({
    baseUrl: "https://baton.test/", XMLHttpRequestImpl: FakeUpload,
    getWorkspaceId: () => "workspace", getCsrfToken: () => "csrf",
  });
}
const file = () => new File(["notes"], "notes.txt", { type: "text/plain" });

test("upload sends a single file in FormData with credentials and reports byte progress", async () => {
  const onProgress = vi.fn();
  const result = uploadApi().uploadAttachment(file(), { onProgress });
  const xhr = FakeUpload.latest;
  expect(xhr.open).toHaveBeenCalledWith("POST", "https://baton.test/api/attachments");
  expect(xhr.withCredentials).toBe(true);
  expect(xhr.setRequestHeader.mock.calls).toEqual([["x-csrf-token", "csrf"], ["x-workspace-id", "workspace"]]);
  const form = xhr.send.mock.calls[0]?.[0];
  expect(form).toBeInstanceOf(FormData);
  expect(Array.from(form?.keys() ?? [])).toEqual(["file"]);
  expect(form?.get("file")).toMatchObject({ name: "notes.txt", size: 5 });
  xhr.upload.onprogress?.({ lengthComputable: true, loaded: 3, total: 5 });
  xhr.upload.onprogress?.({ lengthComputable: false, loaded: 4, total: 0 });
  expect(onProgress.mock.calls).toEqual([[{ loaded: 3, total: 5 }], [{ loaded: 4, total: null }]]);
  xhr.respond(201, attachment);
  await expect(result).resolves.toEqual(parsedAttachment);
});

test.each([[413, "file_too_large"], [415, "unsupported_media_type"], [400, "validation"]] as const)(
  "upload maps HTTP %i to %s", async (status, code) => {
    const result = uploadApi().uploadAttachment(file());
    FakeUpload.latest.respond(status, { error: { code, message: "Failed", field: "file" } });
    await expect(result).rejects.toMatchObject({ status, code, field: "file" });
  },
);

test("upload maps network and abort failures separately and skips a pre-aborted upload", async () => {
  const lost = uploadApi().uploadAttachment(file());
  FakeUpload.latest.onerror?.();
  await expect(lost).rejects.toMatchObject({ status: 0, code: "network" });

  const controller = new AbortController();
  const pending = uploadApi().uploadAttachment(file(), { signal: controller.signal });
  const xhr = FakeUpload.latest;
  controller.abort();
  await expect(pending).rejects.toMatchObject({ status: 0, code: "aborted" });
  expect(xhr.abort).toHaveBeenCalledOnce();
  await expect(uploadApi().uploadAttachment(file(), { signal: controller.signal }))
    .rejects.toMatchObject({ code: "aborted" });
  expect(FakeUpload.latest).toBe(xhr);
});

test("createComment sends client_op_id and busy_actions and parses triggered_runs and run_inputs", async () => {
  const triggeredRun = {
    id: "run-1", workspace_id: "ws-1", scope: "issue", issue_id: "issue", chat_id: null, squad_id: "squad-1",
    agent_id: "agent-1", runtime_id: "rt-1", trigger_kind: "mention", status: "queued", attempt: 1,
    steerable: false, run_mode: "rpc", created_at: time, updated_at: time,
  };
  const runInput = {
    id: "inp-1", run_id: "run-1", kind: "steer_comment", source_comment_id: "comment", source_chat_message_id: null,
    author_type: "member", author_id: "member", body: "Note", status: "pending", failure_reason: "",
    fallback_run_id: null, delivered_at: null, created_at: time,
  };
  const fetch = vi.fn<typeof globalThis.fetch>()
    .mockResolvedValueOnce(Response.json({ comment, triggered_runs: [triggeredRun], run_inputs: [runInput] }, { status: 201 }))
    .mockResolvedValueOnce(Response.json({ comment, triggered_runs: [], run_inputs: [] }, { status: 200 }));
  const api = createApiClient({ baseUrl: "", fetch });

  const created = await api.createComment("issue", {
    body: "Note",
    client_op_id: "op-123",
    busy_actions: { "agent-1": { action: "steer", target_run_id: "run-active" } },
  });
  expect(JSON.parse(String(fetch.mock.calls[0]?.[1]?.body))).toEqual({
    body: "Note",
    client_op_id: "op-123",
    busy_actions: { "agent-1": { action: "steer", target_run_id: "run-active" } },
  });
  expect(created).toEqual({
    comment: parsedComment,
    triggeredRuns: [{
      id: "run-1", workspaceId: "ws-1", scope: "issue", issueId: "issue", chatId: null, squadId: "squad-1",
      agentId: "agent-1", runtimeId: "rt-1", triggerKind: "mention", status: "queued", attempt: 1,
      steerable: false, runMode: "rpc", createdAt: time, updatedAt: time,
    }],
    runInputs: [{
      id: "inp-1", runId: "run-1", kind: "steer_comment", sourceCommentId: "comment", sourceChatMessageId: null,
      authorType: "member", authorId: "member", body: "Note", status: "pending", failureReason: "",
      fallbackRunId: null, deliveredAt: null, createdAt: time,
    }],
  });

  const minimal = await api.createComment("issue", { body: "Note" });
  expect(minimal).toEqual({ comment: parsedComment, triggeredRuns: [], runInputs: [] });
});

test.each([
  "busy_runs_require_action",
  "busy_run_state_changed",
  "run_not_steerable",
] as const)("409 %s preserves error.details and parses with parseBusyRunConflict", async (code) => {
  const recipients = [{
    agent_id: "agent-1",
    agent_name: "Reviewer",
    run_id: "run-1",
    status: "future_state",
    steerable: true,
  }, {
    agent_id: "agent-2",
    agent_name: "Single-shot engine",
    run_id: "run-2",
    status: "running",
    steerable: false,
    engine_steerable: false,
  }];
  const fetch = vi.fn<typeof globalThis.fetch>().mockResolvedValue(Response.json({
    error: { code, message: "Busy", details: { busy_recipients: recipients } },
  }, { status: 409 }));
  const api = createApiClient({ baseUrl: "", fetch });
  const err = await api.createComment("issue", { body: "Hi" }).catch((value: unknown) => value);
  expect(err).toBeInstanceOf(ApiError);
  expect(parseBusyRunConflict(err)).toEqual({
    code,
    // A server that does not report the engine's capability leaves the reason unknown.
    busy_recipients: [{ ...recipients[0], status: "unknown", engine_steerable: true }, recipients[1]],
  });
});

test("parseBusyRunConflict accepts empty busy_recipients and returns null for unrelated errors", () => {
  const emptyStateChanged = new ApiError("State changed", {
    status: 409,
    code: "busy_run_state_changed",
    details: { busy_recipients: [] },
  });
  expect(parseBusyRunConflict(emptyStateChanged)).toEqual({
    code: "busy_run_state_changed",
    busy_recipients: [],
  });
  expect(parseBusyRunConflict(new ApiError("Bad", { status: 400, code: "busy_runs_require_action", details: { busy_recipients: [] } }))).toBeNull();
  expect(parseBusyRunConflict(new ApiError("Other", { status: 409, code: "client_op_conflict" }))).toBeNull();
  expect(parseBusyRunConflict(new ApiError("Missing details", { status: 409, code: "busy_runs_require_action" }))).toBeNull();
  expect(parseBusyRunConflict(new Error("generic"))).toBeNull();
  expect(parseBusyRunConflict(null)).toBeNull();
});

test("strict collaboration envelopes reject bare comments, missing arrays, and top-level busy_recipients", async () => {
  const fetch = vi.fn<typeof globalThis.fetch>()
    .mockResolvedValueOnce(Response.json(comment, { status: 201 }))
    .mockResolvedValueOnce(Response.json({ comment }, { status: 201 }))
    .mockResolvedValueOnce(Response.json({
      error: {
        code: "busy_runs_require_action",
        message: "Busy",
        busy_recipients: [{ agent_id: "a", agent_name: "Bot", run_id: "r", status: "running", steerable: true }],
      },
    }, { status: 409 }));
  const api = createApiClient({ baseUrl: "", fetch });

  await expect(api.createComment("issue", { body: "Bare" })).rejects.toMatchObject({ code: "invalid_response" });
  await expect(api.createComment("issue", { body: "Missing arrays" })).rejects.toMatchObject({ code: "invalid_response" });
  const err = await api.createComment("issue", { body: "Top level" }).catch((value: unknown) => value);
  expect(err).toBeInstanceOf(ApiError);
  expect(parseBusyRunConflict(err)).toBeNull();
});

test("generateClientOpId falls back safely when crypto.randomUUID is unavailable", () => {
  const originalCrypto = globalThis.crypto;
  try {
    Object.defineProperty(globalThis, "crypto", {
      configurable: true,
      value: {
        getRandomValues: (bytes: Uint8Array) => {
          for (let i = 0; i < bytes.length; i += 1) bytes[i] = i + 1;
          return bytes;
        },
      },
    });
    const uuidFallback = generateClientOpId();
    expect(uuidFallback).toMatch(/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/iu);

    Object.defineProperty(globalThis, "crypto", { configurable: true, value: undefined });
    const first = generateClientOpId();
    const second = generateClientOpId();
    expect(first).toBeTruthy();
    expect(second).toBeTruthy();
    expect(first).not.toBe(second);
  } finally {
    Object.defineProperty(globalThis, "crypto", { configurable: true, value: originalCrypto });
  }
});
