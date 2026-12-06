import { ApiError, AttachmentSchema } from "@baton/core";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { t } from "../i18n";
import { AuthGuard } from "../shared/auth-guard";
import { WorkspaceGuard } from "../platform/workspace-guard";
import { failure, mountSettings } from "../settings/settings-test-support";
import { activeAgent, archivedAgent, click, fill, me, setup, workspace } from "../test-support";
import { CommentEditor } from "./comment-editor";
import { NewComment } from "./comment-thread";
import { project as atlas } from "./issue-test-support";

const member = { userId: "12345678-aaaa-4aaa-aaaa-123456789abc", name: "Alice [QA]", email: "a@example.test", avatar: "", role: "owner" } as const;
const agent = { ...activeAgent, id: "12345678-bbbb-4bbb-abbb-123456789abc" };
const squad = { id: "12345678-cccc-4ccc-accc-123456789abc", name: "Release Crew", leader_agent_id: agent.id,
  workspace_id: workspace.id, mode: "leader_dispatch", created_by: member.userId, created_at: agent.created_at,
  updated_at: agent.updated_at, archived_at: null };
const commentPath = "/api/issues/issue/comments";
const recipient = { agent_id: agent.id, agent_name: agent.name, run_id: "old-run", status: "running", steerable: true,
  engine_steerable: true } as const;
const claimed = { ...recipient, agent_id: "claimed-agent", agent_name: "Claimed Bot", run_id: "claimed-run",
  status: "claimed", steerable: false } as const;
const queued = { ...recipient, agent_id: "queue-agent", agent_name: "Queue Bot", run_id: "queue-run" };
const ignored = { ...recipient, agent_id: "ignore-agent", agent_name: "Ignore Bot", run_id: "ignore-run" };
const comment = { id: "comment", issue_id: "issue", root_id: null, reply_to_id: null,
  author: { type: "member", id: member.userId }, body: "Please continue", is_note: false, mentions: [], revision: 1,
  deleted: false, created_at: agent.created_at, updated_at: agent.updated_at };
const editor = <NewComment issueId="issue" members={[member]} membersReady apiBase="https://baton.test" />;
const opId = expect.stringMatching(/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/iu);

test("the empty composer offers a recipient and sends a plain note for one comment", async () => {
  const { writes } = mountSettings(<NewComment issueId="issue" members={[member]} membersReady apiBase=""
    assignee={{ type: "agent", id: agent.id }} />, (path, method) => {
    if (path === commentPath + "/preview") return Response.json({
      recipients: [{ type: "agent", id: agent.id, name: agent.name, outcome: "start", reason: "routed" }],
    });
    if (path === commentPath && method === "POST") {
      return Response.json({ comment, triggered_runs: [], run_inputs: [] }, { status: 201 });
    }
    return failure("unexpected", 500);
  });
  const field = await screen.findByRole("textbox", { name: t("issueCommentBody") });
  expect(field).toHaveProperty("value", "");
  fireEvent.click(await screen.findByRole("button", { name: `${agent.name} · 发送后开始` }));
  const menu = await screen.findByRole("menu");
  expect(within(menu).getByText(`${agent.name} · 负责人`)).toBeTruthy();
  expect(within(menu).getByRole("menuitemradio", { name: "发送后开始 — 立即开始。", checked: true })).toBeTruthy();
  fireEvent.click(within(menu).getByRole("menuitemradio", { name: "本次不会开始" }));
  fireEvent.change(field, { target: { value: "Context only" } });
  click(t("issueSend"));
  await waitFor(() => expect(writes.filter(row => row.path === commentPath).at(-1)?.body).toMatchObject({
    body: "Context only", is_note: true,
  }));
  expect(await screen.findByRole("button", { name: `${agent.name} · 发送后开始` })).toBeTruthy();
});

test.each([
  ["member", member.userId, "Alice ", "Alice \\[QA\\]", "mentionMember"],
  ["agent", agent.id, "Dispatch", agent.name, "mentionAgent"],
  ["squad", squad.id, "Crew", squad.name, "mentionSquad"],
] as const)("inserts a canonical %s mention at the caret from the keyboard", async (type, id, query, name, label) => {
  const { writes } = mountSettings(editor, path => {
    if (path === "/api/agents") return Response.json({ agents: [agent, archivedAgent] });
    if (path === "/api/squads") return Response.json({ squads: [squad] });
    return failure("unexpected", 500);
  });
  const textarea = await screen.findByRole("textbox", { name: t("issueCommentBody") });
  expect(screen.getByText(t("commentNoteHint"))).toBeTruthy();
  const typed = `Ask @${query}`;
  fireEvent.change(textarea, { target: { value: `${typed}about this`, selectionStart: typed.length, selectionEnd: typed.length } });
  const list = await screen.findByRole("listbox", { name: t("mentionActors") });
  const option = within(list).getByRole("option");
  expect(within(option).getByText(t(label))).toBeTruthy();
  expect(textarea.parentElement?.querySelector("mark")).toBeNull();
  fireEvent.keyDown(textarea, { key: "Enter" });
  // The input shows the plain name; the comment is sent with the canonical link.
  const inserted = `Ask @${name.replace(/\\(.)/gu, "$1")} `;
  expect(textarea).toHaveProperty("value", inserted + "about this");
  expect(textarea.parentElement?.querySelector("mark")?.textContent).toBe(inserted.trim().slice(4));
  expect(textarea).toHaveProperty("selectionStart", inserted.length);
  expect(screen.queryByRole("listbox")).toBeNull();
  const copy = inserted.trim().slice(4);
  fireEvent.change(textarea, { target: { value: inserted + "about this " + copy } });
  expect(textarea.parentElement?.querySelectorAll("mark")).toHaveLength(1);
  click(t("issueSend"));
  await waitFor(() => expect(writes.at(-1)?.body).toMatchObject({ body: `Ask [@${name}](mention://${type}/${id}) about this ${copy}` }));
});

test("the caret lands after a mention picked with Enter when the last character came without a key event", async () => {
  mountSettings(editor, path => {
    if (path === "/api/agents") return Response.json({ agents: [agent] });
    if (path === "/api/squads") return Response.json({ squads: [] });
    return failure("unexpected", 500);
  });
  const textarea = await screen.findByRole("textbox", { name: t("issueCommentBody") });
  textarea.focus();
  fireEvent.focusIn(textarea);
  fireEvent.change(textarea, { target: { value: "@Dis tail", selectionStart: 4, selectionEnd: 4 } });
  await screen.findByRole("listbox", { name: t("mentionActors") });
  // An input method or a paste adds text with no key event, so React first learns the new caret during
  // the Enter that picks the mention and reports it after the insertion has been worked out.
  fireEvent.change(textarea, { target: { value: "@Disp tail", selectionStart: 5, selectionEnd: 5 } });
  fireEvent.keyDown(textarea, { key: "Enter" });
  expect(textarea).toHaveProperty("value", `@${agent.name}  tail`);
  expect(textarea).toHaveProperty("selectionStart", agent.name.length + 2);
});

test("the picker filters archived actors and squads without an active leader", async () => {
  mountSettings(editor, path => {
    if (path === "/api/agents") return Response.json({ agents: [agent, archivedAgent] });
    if (path === "/api/squads") return Response.json({ squads: [
      squad, { ...squad, id: "another", name: "Leader archived", leader_agent_id: archivedAgent.id },
      { ...squad, id: "archived", name: "Archived squad", archived_at: agent.created_at },
    ] });
    return failure("unexpected", 500);
  });
  const textarea = await screen.findByRole("textbox", { name: t("issueCommentBody") });
  fireEvent.change(textarea, { target: { value: "@", selectionStart: 1, selectionEnd: 1 } });
  const option = await screen.findByRole("option", { name: `${squad.name} ${t("mentionSquad")}` });
  expect(screen.getAllByRole("option")).toHaveLength(3);
  fireEvent.keyDown(textarea, { key: "ArrowUp" });
  expect(option.getAttribute("aria-selected")).toBe("true");
  expect(textarea.getAttribute("aria-activedescendant")).toBe(option.id);
  fireEvent.keyDown(textarea, { key: "Escape" });
  expect(screen.queryByRole("listbox")).toBeNull();
});

test("resends all four choices with pinned targets and refreshes a stale conflict using the same operation ID", async () => {
  let attempts = 0;
  const { writes } = mountSettings(editor, (path, method) => {
    if (path !== commentPath || method !== "POST") return failure("unexpected", 500);
    if (++attempts === 1) return failure("busy_runs_require_action", 409, {
      details: { busy_recipients: [recipient, claimed, queued, ignored] },
    });
    if (attempts === 2) return failure("busy_run_state_changed", 409, {
      details: { busy_recipients: [{ ...recipient, run_id: "next-run", agent_name: "Renamed Bot" }] },
    });
    return Response.json({ comment, triggered_runs: [], run_inputs: [] }, { status: 201 });
  });

  await screen.findByRole("textbox", { name: t("issueCommentBody") });
  fill(t("issueCommentBody"), comment.body);
  click(t("issueSend"));
  const dialog = await screen.findByRole("dialog", { name: t("busyRunTitle") });
  const claimedGroup = within(dialog).getByRole("group", { name: claimed.agent_name });
  expect(within(claimedGroup).getByText(t("runClaimed"))).toBeTruthy();
  expect(within(claimedGroup).getByText(t("busyRunNotSteerable"))).toBeTruthy();
  expect(within(claimedGroup).getByRole("radio", { name: t("busyRunSteer") })).toHaveProperty("disabled", true);
  // Pre-selects steer when steerable and queue otherwise so confirm is ready immediately.
  expect(within(within(dialog).getByRole("group", { name: recipient.agent_name })).getByRole("radio", { name: t("busyRunSteer") })).toHaveProperty("checked", true);
  expect(within(claimedGroup).getByRole("radio", { name: t("busyRunQueue") })).toHaveProperty("checked", true);
  expect(within(dialog).getByRole("button", { name: t("busyRunConfirm") })).toHaveProperty("disabled", false);
  for (const [name, action] of [[recipient.agent_name, "busyRunSteer"], [claimed.agent_name, "busyRunRestart"],
    [queued.agent_name, "busyRunQueue"], [ignored.agent_name, "busyRunIgnore"]] as const) {
    const group = within(dialog).getByRole("group", { name });
    fireEvent.click(within(group).getByRole("radio", { name: t(action) }));
  }
  click(t("busyRunConfirm"));

  await screen.findByRole("alert");
  expect(screen.getByText(t("busyRunChanged"))).toBeTruthy();
  expect(screen.queryByRole("group", { name: claimed.agent_name })).toBeNull();
  expect(screen.getByRole("group", { name: "Renamed Bot" })).toBeTruthy();
  expect(screen.getByRole("button", { name: t("busyRunConfirm") })).toHaveProperty("disabled", false);
  fireEvent.click(screen.getByRole("radio", { name: t("busyRunRestart") }));
  click(t("busyRunConfirm"));

  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(screen.getByRole("textbox", { name: t("issueCommentBody") })).toHaveProperty("value", "");
  const first = writes[0]?.body;
  expect(first).toEqual({ body: comment.body, attachment_ids: [], client_op_id: opId });
  if (typeof first !== "object" || !first) throw new Error("Expected a comment send");
  expect(writes[1]?.body).toEqual({ ...first, busy_actions: {
    [recipient.agent_id]: { action: "steer", target_run_id: recipient.run_id },
    [claimed.agent_id]: { action: "restart", target_run_id: claimed.run_id },
    [queued.agent_id]: { action: "queue" },
    [ignored.agent_id]: { action: "ignore" },
  } });
  expect(writes[2]?.body).toEqual({ ...first, busy_actions: {
    [recipient.agent_id]: { action: "restart", target_run_id: "next-run" },
  } });
  fill(t("issueCommentBody"), comment.body);
  click(t("issueSend"));
  await waitFor(() => expect(writes).toHaveLength(4));
  expect(writes[3]?.body).toEqual({ body: comment.body, attachment_ids: [], client_op_id: opId });
  expect(writes[3]?.body).not.toEqual(writes[0]?.body);
});

test("explains an engine that cannot take input during a run and offers the next turn instead", async () => {
  const singleShot = { ...recipient, agent_id: "single-shot-agent", agent_name: "Single-shot Bot", run_id: "single-shot-run",
    steerable: false, engine_steerable: false };
  const warming = { ...recipient, agent_id: "warming-agent", agent_name: "Warming Bot", run_id: "warming-run",
    steerable: false, engine_steerable: true };
  const { writes } = mountSettings(editor, (path, method) => {
    if (path !== commentPath || method !== "POST") return failure("unexpected", 500);
    if (writes.length > 1) return Response.json({ comment, triggered_runs: [], run_inputs: [] }, { status: 201 });
    return failure("busy_runs_require_action", 409, { details: { busy_recipients: [singleShot, warming, claimed] } });
  });

  await screen.findByRole("textbox", { name: t("issueCommentBody") });
  fill(t("issueCommentBody"), comment.body);
  click(t("issueSend"));
  const dialog = await screen.findByRole("dialog", { name: t("busyRunTitle") });
  expect(within(dialog).queryByText("等它跑完再处理")).toBeNull();

  const engine = within(dialog).getByRole("group", { name: singleShot.agent_name });
  expect(within(engine).getByText("此引擎不支持加入当前运行。")).toBeTruthy();
  expect(within(engine).queryByText(t("busyRunNotSteerable"))).toBeNull();
  expect(within(engine).getByRole("radio", { name: "加入当前运行" })).toHaveProperty("disabled", true);
  expect(within(engine).getByRole("radio", { name: "下一轮处理" })).toHaveProperty("disabled", false);

  // A capable engine whose session is not ready yet keeps the generic line, running or only claimed.
  for (const name of [warming.agent_name, claimed.agent_name]) {
    const group = within(dialog).getByRole("group", { name });
    expect(within(group).getByText(t("busyRunNotSteerable"))).toBeTruthy();
    expect(within(group).queryByText(t("busyRunEngineNotSteerable"))).toBeNull();
    expect(within(group).getByRole("radio", { name: t("busyRunSteer") })).toHaveProperty("disabled", true);
  }

  for (const name of [singleShot.agent_name, warming.agent_name, claimed.agent_name]) {
    fireEvent.click(within(within(dialog).getByRole("group", { name })).getByRole("radio", { name: "下一轮处理" }));
  }
  click(t("busyRunConfirm"));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(writes[1]?.body).toMatchObject({ busy_actions: {
    [singleShot.agent_id]: { action: "queue" }, [warming.agent_id]: { action: "queue" }, [claimed.agent_id]: { action: "queue" },
  } });
});

test("uploading an image after a table inserts a separate paragraph and its link can still be removed", async () => {
  const attachment = AttachmentSchema.parse({ id: "image", filename: "chart.png", content_type: "image/png",
    size: 3, url: "/api/attachments/image", created_at: agent.created_at });
  setup(<AuthGuard><WorkspaceGuard slug={workspace.slug}>{editor}</WorkspaceGuard></AuthGuard>, {
    cachedMe: me, api: { uploadAttachment: async () => attachment, deleteAttachment: async () => undefined },
  });
  const field = await screen.findByRole("textbox", { name: t("issueCommentBody") });
  const table = "| A | B |\n| --- | --- |\n| 1 | 2 |";
  fireEvent.change(field, { target: { value: table } });
  fireEvent.change(screen.getByLabelText(t("issueAttachFiles")), {
    target: { files: [new File(["png"], attachment.filename, { type: "image/png" })] },
  });
  await waitFor(() => expect(field).toHaveProperty("value", table + "\n\n![chart.png](/api/attachments/image)"));
  click(t("issueRemoveNamedAttachment", { name: attachment.filename }));
  expect(field).toHaveProperty("value", table + "\n\n");
});

test("an uploaded attachment disables steer even when the active run supports it", async () => {
  const attachment = AttachmentSchema.parse({ id: "file", filename: "notes.txt", content_type: "text/plain",
    size: 3, url: "/api/attachments/file", created_at: agent.created_at });
  const createComment = vi.fn().mockRejectedValue(new ApiError("busy", {
    status: 409, code: "run_not_steerable", details: { busy_recipients: [recipient] },
  }));
  setup(<AuthGuard><WorkspaceGuard slug={workspace.slug}>{editor}</WorkspaceGuard></AuthGuard>, {
    cachedMe: me,
    api: { createComment, uploadAttachment: async () => attachment },
  });
  const textarea = await screen.findByRole("textbox", { name: t("issueCommentBody") });
  fireEvent.change(screen.getByLabelText(t("issueAttachFiles")), {
    target: { files: [new File(["abc"], attachment.filename, { type: "text/plain" })] },
  });
  await waitFor(() => expect(textarea).toHaveProperty("value", "[notes.txt](/api/attachments/file)"));
  click(t("issueSend"));
  const dialog = await screen.findByRole("dialog", { name: t("busyRunTitle") });
  expect(within(dialog).getByText(t("runRunning"))).toBeTruthy();
  expect(within(dialog).getByText(t("busyRunWithAttachments"), { exact: false })).toBeTruthy();
  expect(within(dialog).getByRole("radio", { name: t("busyRunSteer") })).toHaveProperty("disabled", true);
  click(t("cancel"));
  expect(textarea).toHaveProperty("value", "[notes.txt](/api/attachments/file)");
  click(t("issueSend"));
  await screen.findByRole("dialog");
  expect(createComment).toHaveBeenCalledTimes(2);
  expect(createComment.mock.calls[1]).toEqual(createComment.mock.calls[0]);
  expect(createComment).toHaveBeenCalledWith("issue", expect.objectContaining({ attachmentIds: ["file"], client_op_id: opId }));
});

test("editing a comment draft from A to B and back to A after failure rotates client_op_id", async () => {
  let calls = 0;
  const { writes } = mountSettings(editor, (path, method) => {
    if (path !== commentPath || method !== "POST") return failure("unexpected", 500);
    calls += 1;
    if (calls < 3) return failure("network", 500);
    return Response.json({ comment, triggered_runs: [], run_inputs: [] }, { status: 201 });
  });

  await screen.findByRole("textbox", { name: t("issueCommentBody") });
  fill(t("issueCommentBody"), "Draft A");
  click(t("issueSend"));
  await waitFor(() => expect(writes).toHaveLength(1));

  // Unchanged retry keeps the same client_op_id.
  click(t("issueSend"));
  await waitFor(() => expect(writes).toHaveLength(2));
  const firstOpId = (writes[0]?.body as { client_op_id?: string }).client_op_id;
  const retryOpId = (writes[1]?.body as { client_op_id?: string }).client_op_id;
  expect(firstOpId).toEqual(opId);
  expect(retryOpId).toBe(firstOpId);

  // Edit A -> B -> A must rotate client_op_id.
  fill(t("issueCommentBody"), "Draft B");
  fill(t("issueCommentBody"), "Draft A");
  click(t("issueSend"));
  await waitFor(() => expect(writes).toHaveLength(3));
  const rotatedOpId = (writes[2]?.body as { client_op_id?: string }).client_op_id;
  expect(rotatedOpId).toEqual(opId);
  expect(rotatedOpId).not.toBe(firstOpId);
});

test("Cmd+Enter and Ctrl+Enter submit comments directly from the editor", async () => {
  const { writes } = mountSettings(editor, (path, method) => {
    if (path !== commentPath || method !== "POST") return failure("unexpected", 500);
    return Response.json({ comment, triggered_runs: [], run_inputs: [] }, { status: 201 });
  });

  const textarea = await screen.findByRole("textbox", { name: t("issueCommentBody") });
  fill(t("issueCommentBody"), "Sent via Meta+Enter");
  fireEvent.keyDown(textarea, { key: "Enter", metaKey: true });
  await waitFor(() => expect(writes).toHaveLength(1));
  expect(writes[0]?.body).toMatchObject({ body: "Sent via Meta+Enter" });

  const nextTextarea = await screen.findByRole("textbox", { name: t("issueCommentBody") });
  fill(t("issueCommentBody"), "Sent via Ctrl+Enter");
  fireEvent.keyDown(nextTextarea, { key: "Enter", ctrlKey: true });
  await waitFor(() => expect(writes).toHaveLength(2));
  expect(writes[1]?.body).toMatchObject({ body: "Sent via Ctrl+Enter" });
});

test("editing a saved comment resolves document mention titles without losing edits or shifting the caret when titles arrive late", async () => {
  const docId = "12345678-6666-4666-8666-123456789006";
  const docTitle = "Release Architecture";
  const docRecord = {
    id: docId,
    workspace_id: workspace.id,
    project_id: null,
    parent_id: null,
    title: docTitle,
    icon: "",
    position: 0,
    revision: 1,
    created_by_type: "member",
    created_by_id: member.userId,
    updated_by_type: "member",
    updated_by_id: member.userId,
    archived_at: null,
    created_at: agent.created_at,
    updated_at: agent.updated_at,
  };
  const savedMarkdown = `Check [doc](mention://doc/${docId}) please`;

  // 1. Unchanged edit saves byte-for-byte identical markdown while displaying @<title>.
  const submittedUnchanged = vi.fn(async () => {});
  const firstMount = mountSettings(
    <CommentEditor
      initial={savedMarkdown}
      autoFocus
      issueId="issue"
      members={[member]}
      membersReady
      allowUploads={false}
      label={t("issueEditCommentBody")}
      comment="edit"
      submitLabel={t("save")}
      pending={false}
      onSubmit={submittedUnchanged}
    />,
    path => (path === "/api/docs" ? Response.json({ docs: [docRecord] }) : failure("unexpected", 500)),
  );
  const firstBox = await screen.findByRole("textbox", { name: t("issueEditCommentBody") }) as HTMLTextAreaElement;
  await waitFor(() => expect(firstBox.value).toBe(`Check @${docTitle} please`));
  expect(firstBox.parentElement?.querySelector("mark")?.textContent).toBe(`@${docTitle}`);
  click(t("save"));
  await waitFor(() => expect(submittedUnchanged).toHaveBeenCalledWith(savedMarkdown, []));
  firstMount.unmount();

  // 2. Titles arrive after the user has already started typing: keep text and shift the caret accurately.
  let resolveDocs!: (response: Response) => void;
  const pendingDocs = new Promise<Response>(resolve => {
    resolveDocs = resolve;
  });
  const submittedEdited = vi.fn(async () => {});
  mountSettings(
    <CommentEditor
      initial={savedMarkdown}
      autoFocus
      issueId="issue"
      members={[member]}
      membersReady
      allowUploads={false}
      label={t("issueEditCommentBody")}
      comment="edit"
      submitLabel={t("save")}
      pending={false}
      onSubmit={submittedEdited}
    />,
    path => (path === "/api/docs" ? pendingDocs : failure("unexpected", 500)),
  );
  const box = await screen.findByRole("textbox", { name: t("issueEditCommentBody") }) as HTMLTextAreaElement;
  expect(box.value).toBe("Check @doc please");

  // User types "! " at the front and places caret inside "ple|ase" (after @doc) before titles load.
  const typedBeforeLoad = "! Check @doc please";
  const caretBeforeLoad = "! Check @doc ple".length;
  fireEvent.change(box, {
    target: { value: typedBeforeLoad, selectionStart: caretBeforeLoad, selectionEnd: caretBeforeLoad },
  });
  expect(box.value).toBe(typedBeforeLoad);

  resolveDocs(Response.json({ docs: [docRecord] }));
  const expectedAfterLoad = `! Check @${docTitle} please`;
  const expectedCaretAfterLoad = `! Check @${docTitle} ple`.length;
  await waitFor(() => expect(box.value).toBe(expectedAfterLoad));
  expect(box.parentElement?.querySelector("mark")?.textContent).toBe(`@${docTitle}`);
  expect(box.selectionStart).toBe(expectedCaretAfterLoad);
  expect(box.selectionEnd).toBe(expectedCaretAfterLoad);

  click(t("save"));
  await waitFor(() => expect(submittedEdited).toHaveBeenCalledWith(`! ${savedMarkdown}`, []));
});

test("the routing preview follows the reply draft and a failed preview allows posting", async () => {
  const previews: unknown[] = [];
  const { writes } = mountSettings(<NewComment issueId="issue" replyToId="root" members={[member]} membersReady apiBase="https://baton.test" />, (path, _method, body) => {
    if (path === commentPath + "/preview") {
      previews.push(body);
      if (previews.length > 1) return failure("unexpected", 500);
      return Response.json({ recipients: [
        { type: "agent", id: agent.id, name: agent.name, outcome: "start", reason: "routed" },
        { type: "squad", id: squad.id, name: squad.name, outcome: "skipped", reason: "backlog" },
        { type: "agent", id: "ae595c3a-ddf6-46b9-b375-46067bca6b1b", name: "Another bot", outcome: "skipped", reason: "new_reason" },
      ] });
    }
    if (path === commentPath) return Response.json({ comment, triggered_runs: [], run_inputs: [] }, { status: 201 });
    return failure("unexpected", 500);
  });
  await screen.findByRole("textbox", { name: t("issueReplyBody") });
  expect(await screen.findByRole("button", { name: `${agent.name} · ${t("commentRecipientStart")}` })).toBeTruthy();
  expect(previews).toEqual([{ body: "", reply_to_id: "root" }]);
  fill(t("issueReplyBody"), "A correction");
  expect(await screen.findByRole("button", { name: t("commentRecipientUnavailable") })).toBeTruthy();
  expect(previews.at(-1)).toEqual({ body: "A correction", reply_to_id: "root" });
  click(t("issueSend"));
  await waitFor(() => expect(writes.at(-1)).toMatchObject({
    path: commentPath, body: { body: "A correction", reply_to_id: "root" },
  }));
});

test("the description editor offers projects and stores a canonical project mention", async () => {
  const projectId = "12345678-dddd-4ddd-addd-123456789abc";
  const project = { ...atlas, id: projectId };
  const submitted = vi.fn(async () => {});
  mountSettings(
    <CommentEditor issueId="issue" members={[member]} membersReady allowUploads={false} label={t("issueDescription")}
      submitLabel={t("save")} pending={false} onSubmit={submitted} />,
    path => path === "/api/projects" ? Response.json({ projects: [project] })
      : path === "/api/docs" ? Response.json({ docs: [] }) : failure("unexpected", 500),
  );
  const textarea = await screen.findByRole("textbox", { name: t("issueDescription") });
  fireEvent.change(textarea, { target: { value: "See @Atl", selectionStart: 8, selectionEnd: 8 } });
  const list = await screen.findByRole("listbox");
  fireEvent.click(await within(list).findByRole("option", { name: /Atlas/u }));
  click(t("save"));
  await waitFor(() => expect(submitted).toHaveBeenCalledWith(`See [@Atlas](mention://project/${projectId}) `, []));
});

test("a slash term offers the routed agent's enabled skills and inserts the chosen one", async () => {
  const binding = (skill_id: string, name: string, enabled: boolean) => ({ workspace_id: workspace.id, agent_id: agent.id, skill_id,
    enabled, created_at: agent.created_at, updated_at: agent.updated_at, name, description: "", source_kind: "manual" });
  mountSettings(<NewComment issueId="issue" members={[member]} membersReady apiBase="" assignee={{ type: "agent", id: agent.id }} />,
    path => {
      if (path === commentPath + "/preview") return Response.json({
        recipients: [{ type: "agent", id: agent.id, name: agent.name, outcome: "start", reason: "routed" }],
      });
      if (path === `/api/agents/${agent.id}/skills`) {
        return Response.json({ skills: [binding("s1", "review-pr", true), binding("s2", "review-old", false)] });
      }
      return failure("unexpected", 500);
    });
  const field = await screen.findByRole("textbox", { name: t("issueCommentBody") });
  await screen.findByRole("button", { name: `${agent.name} · 发送后开始` });
  fireEvent.change(field, { target: { value: "/", selectionStart: 1, selectionEnd: 1 } });
  expect(screen.queryByRole("listbox", { name: t("composerSkillListLabel") })).toBeNull();
  fireEvent.change(field, { target: { value: "/rev", selectionStart: 4, selectionEnd: 4 } });
  const list = await screen.findByRole("listbox", { name: t("composerSkillListLabel") });
  expect(within(list).getAllByRole("option").map(option => option.textContent)).toEqual(["/review-pr"]);
  fireEvent.keyDown(field, { key: "Enter" });
  expect(field).toHaveProperty("value", "/review-pr ");
  expect(screen.queryByRole("listbox", { name: t("composerSkillListLabel") })).toBeNull();
});
