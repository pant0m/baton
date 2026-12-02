import { AgentSchema, createApiClient } from "@baton/core";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { t } from "../i18n";
import { WorkspaceGuard } from "../platform/workspace-guard";
import { runTriggerLabel } from "../runs/run-display";
import { RunInputs } from "../runs/run-inputs";
import { AuthGuard } from "../shared/auth-guard";
import { failure } from "../settings/settings-test-support";
import { activeAgent, me, setup, workspace } from "../test-support";
import { IssuePeerAsksSection } from "./issue-peer-asks-section";

const time = "2026-12-02T02:00:00Z";
const laterTime = "2026-12-02T02:15:00Z";

const agentClaude = AgentSchema.parse({
  ...activeAgent,
  id: "agent-claude",
  name: "Claude Architect",
});

const agentCodex = AgentSchema.parse({
  ...activeAgent,
  id: "agent-codex",
  name: "Codex Reviewer",
});

interface WirePeerAsk {
  id: string;
  workspace_id: string;
  issue_id: string;
  asker_agent_id: string;
  asker_run_id: string;
  target_agent_id: string;
  ask_comment_id: string;
  parent_ask_id: string | null;
  depth: number;
  status: string;
  resolution: string;
  target_run_id: string | null;
  reply_comment_id: string | null;
  resume_state: string;
  resume_run_id: string | null;
  question_body: string;
  reply_body: string;
  expires_at: string;
  resolved_at: string | null;
  created_at: string;
  updated_at: string;
}

test("renders pending and answered peer asks, submits human inline reply, and cancels waiting", async () => {
  let peerAsks: WirePeerAsk[] = [
    {
      id: "ask-pending",
      workspace_id: workspace.id,
      issue_id: "issue-101",
      asker_agent_id: agentClaude.id,
      asker_run_id: "run-ask-1",
      target_agent_id: agentCodex.id,
      ask_comment_id: "comment-1",
      parent_ask_id: null,
      depth: 0,
      status: "pending",
      resolution: "",
      target_run_id: "run-target-1",
      reply_comment_id: null,
      resume_state: "none",
      resume_run_id: null,
      question_body: "Can you confirm the WebSocket event payload schema?",
      reply_body: "",
      expires_at: laterTime,
      resolved_at: null,
      created_at: time,
      updated_at: time,
    },
    {
      id: "ask-answered",
      workspace_id: workspace.id,
      issue_id: "issue-101",
      asker_agent_id: agentCodex.id,
      asker_run_id: "run-ask-2",
      target_agent_id: agentClaude.id,
      ask_comment_id: "comment-2",
      parent_ask_id: null,
      depth: 0,
      status: "answered",
      resolution: "agent_reply",
      target_run_id: "run-target-2",
      reply_comment_id: "comment-3",
      resume_state: "enqueued",
      resume_run_id: "run-resume-9",
      question_body: "Which lock rank applies to peer_asks?",
      reply_body: "Rank 15, strictly after run_inputs (rank 14).",
      expires_at: laterTime,
      resolved_at: laterTime,
      created_at: time,
      updated_at: laterTime,
    },
    {
      id: "ask-pending-cancel",
      workspace_id: workspace.id,
      issue_id: "issue-101",
      asker_agent_id: agentClaude.id,
      asker_run_id: "run-ask-3",
      target_agent_id: agentCodex.id,
      ask_comment_id: "comment-4",
      parent_ask_id: null,
      depth: 0,
      status: "pending",
      resolution: "",
      target_run_id: null,
      reply_comment_id: null,
      resume_state: "none",
      resume_run_id: null,
      question_body: "Should we retry if target runtime is offline?",
      reply_body: "",
      expires_at: laterTime,
      resolved_at: null,
      created_at: time,
      updated_at: time,
    },
  ];

  const writes: Array<{ path: string; method: string; body: unknown }> = [];
  const fetch = vi.fn<typeof globalThis.fetch>(async (url, init) => {
    const parsedUrl = new URL(String(url));
    const path = parsedUrl.pathname;
    const method = init?.method ?? "GET";
    const body: unknown = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
    if (method !== "GET") writes.push({ path, method, body });

    if (path === "/api/issues/issue-101/peer-asks" && method === "GET") {
      return Response.json({ peer_asks: peerAsks });
    }
    if (path === "/api/issues/issue-101/peer-asks/ask-pending/reply" && method === "POST") {
      const replyText = (body as { body: string }).body;
      peerAsks = peerAsks.map(item =>
        item.id === "ask-pending"
          ? {
            ...item,
            status: "answered",
            resolution: "human_reply",
            reply_body: replyText,
            resume_state: "enqueued",
            resume_run_id: "run-resume-human",
            resolved_at: laterTime,
            updated_at: laterTime,
          }
          : item,
      );
      return Response.json({ peer_ask: peerAsks.find(item => item.id === "ask-pending") });
    }
    if (path === "/api/issues/issue-101/peer-asks/ask-pending-cancel/cancel" && method === "POST") {
      peerAsks = peerAsks.map(item =>
        item.id === "ask-pending-cancel"
          ? {
            ...item,
            status: "cancelled",
            resolution: "cancelled_by_member",
            resolved_at: laterTime,
            updated_at: laterTime,
          }
          : item,
      );
      return Response.json({ peer_ask: peerAsks.find(item => item.id === "ask-pending-cancel") });
    }
    if (path === "/api/issues/issue-101/comments") return Response.json({ comments: [] });
    if (path === "/api/issues/issue-101/runs") return Response.json({ runs: [], next_cursor: null });
    return failure("unexpected", 500);
  });

  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => workspace.id });
  setup(
    <AuthGuard>
      <WorkspaceGuard slug={workspace.slug}>
        <IssuePeerAsksSection issueId="issue-101" agents={[agentClaude, agentCodex]} />
      </WorkspaceGuard>
    </AuthGuard>,
    { api, cachedMe: me },
  );

  const section = within(await screen.findByTestId("issue-peer-asks-section"));
  expect(section.getByRole("heading", { name: t("peerAsksTitle") })).toBeTruthy();

  // Answered card shows @Codex Reviewer -> @Claude Architect, answered badge, enqueued resume badge, and reply body.
  const answeredRow = await section.findByText("Which lock rank applies to peer_asks?");
  const answeredCard = within(answeredRow.closest("li")!);
  expect(answeredCard.getByText("@Codex Reviewer → @Claude Architect")).toBeTruthy();
  expect(answeredCard.getByText(t("peerAskStatusAnswered"))).toBeTruthy();
  expect(answeredCard.getByText(t("peerAskResumeEnqueued"))).toBeTruthy();
  expect(answeredCard.getByText("Rank 15, strictly after run_inputs (rank 14).")).toBeTruthy();

  // Pending card opens inline reply form and submits human reply.
  const pendingRow = section.getByText("Can you confirm the WebSocket event payload schema?");
  const pendingCard = within(pendingRow.closest("li")!);
  expect(pendingCard.getByText("@Claude Architect → @Codex Reviewer")).toBeTruthy();
  expect(pendingCard.getByText(t("peerAskStatusPending"))).toBeTruthy();

  fireEvent.click(pendingCard.getByRole("button", { name: t("peerAskReplyButton") }));
  const replyInput = pendingCard.getByLabelText(t("peerAskReplyInputLabel"));
  fireEvent.change(replyInput, { target: { value: "Payload carries issue_id and ask_id." } });
  fireEvent.click(pendingCard.getByRole("button", { name: t("peerAskReplySubmit") }));

  await waitFor(() => {
    expect(writes).toContainEqual({
      path: "/api/issues/issue-101/peer-asks/ask-pending/reply",
      method: "POST",
      body: { body: "Payload carries issue_id and ask_id." },
    });
  });
  expect(await pendingCard.findByText("Payload carries issue_id and ask_id.")).toBeTruthy();
  expect(pendingCard.getByText(t("peerAskStatusAnswered"))).toBeTruthy();

  // Second pending card cancels waiting cleanly.
  const cancelRow = section.getByText("Should we retry if target runtime is offline?");
  const cancelCard = within(cancelRow.closest("li")!);
  fireEvent.click(cancelCard.getByRole("button", { name: t("peerAskCancelButton") }));

  await waitFor(() => {
    expect(writes).toContainEqual({
      path: "/api/issues/issue-101/peer-asks/ask-pending-cancel/cancel",
      method: "POST",
      body: {},
    });
  });
  expect(await cancelCard.findByText(t("peerAskStatusCancelled"))).toBeTruthy();
});

test("formats v1.1 run trigger labels and peer_ask / peer_reply run inputs", async () => {
  expect(runTriggerLabel("wakeup")).toBe(t("runTriggerWakeup"));
  expect(runTriggerLabel("peer_ask")).toBe(t("runTriggerPeerAsk"));
  expect(runTriggerLabel("peer_reply")).toBe(t("runTriggerPeerReply"));
  expect(runTriggerLabel("checkpoint_continue")).toBe(t("runTriggerCheckpointContinue"));

  const fetch = vi.fn<typeof globalThis.fetch>(async url => {
    const path = new URL(String(url)).pathname;
    if (path === "/api/runs/run-peer/inputs") {
      return Response.json({
        inputs: [
          {
            id: "inp-ask",
            run_id: "run-peer",
            kind: "peer_ask",
            source_comment_id: "c-1",
            author_type: "agent",
            author_id: agentClaude.id,
            body: "Question from peer agent",
            status: "delivered",
            created_at: time,
          },
          {
            id: "inp-reply",
            run_id: "run-peer",
            kind: "peer_reply",
            source_comment_id: "c-2",
            author_type: "agent",
            author_id: agentCodex.id,
            body: "Answer from peer agent",
            status: "delivered",
            created_at: laterTime,
          },
        ],
      });
    }
    return failure("unexpected", 500);
  });

  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => workspace.id });
  setup(
    <AuthGuard>
      <WorkspaceGuard slug={workspace.slug}>
        <RunInputs runId="run-peer" slug={workspace.slug} />
      </WorkspaceGuard>
    </AuthGuard>,
    { api, cachedMe: me },
  );

  expect(await screen.findByText("Question from peer agent")).toBeTruthy();
  expect(screen.getByText(t("runInputKindPeerAsk"))).toBeTruthy();
  expect(screen.getByText("Answer from peer agent")).toBeTruthy();
  expect(screen.getByText(t("runInputKindPeerReply"))).toBeTruthy();
});
