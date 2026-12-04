import { QueryClient } from "@tanstack/react-query";
import { describe, expect, it, vi } from "vitest";
import {
  applyRealtimeEvents,
  createApiClient,
  IssueDetailSchema,
  IssueReactionsResponseSchema,
  IssueSubscriberManageResultSchema,
  RunSchema,
  workKeys,
} from "../index";

const baseIssueRow = {
  id: "issue-1",
  number: 1,
  identifier: "ACM-1",
  title: "Root Issue",
  description: "Details",
  status_key: "in_progress",
  priority: "medium",
  assignee: null,
  creator: { type: "member", id: "u-1" },
  project_id: null,
  parent_id: null,
  start_date: null,
  due_date: null,
  position: 1000,
  revision: 1,
  created_at: "2026-01-01T00:00:00Z",
  updated_at: "2026-01-01T00:00:00Z",
  sub_issue_count: 1,
  sub_issue_done_count: 0,
  attachments: [],
};

const baseRunRow = {
  id: "run-1",
  workspace_id: "ws-1",
  scope: "issue",
  issue_id: "issue-2",
  chat_id: null,
  squad_id: null,
  agent_id: "agent-1",
  runtime_id: "rt-1",
  trigger_kind: "assign",
  triggered_by_type: "member",
  triggered_by_id: "u-1",
  status: "completed",
  attempt: 1,
  retry_of_run_id: null,
  failure_kind: "",
  failure_message: "",
  claimed_at: "2026-01-01T00:00:01Z",
  started_at: "2026-01-01T00:00:02Z",
  finished_at: "2026-01-01T00:00:10Z",
  last_heartbeat_at: "2026-01-01T00:00:10Z",
  created_at: "2026-01-01T00:00:00Z",
  updated_at: "2026-01-01T00:00:10Z",
};

describe("issue detail completion schemas", () => {
  it("parses IssueDetail reactions and reverse duplicates with safe defaults and unknown actor fallback", () => {
    const minimal = IssueDetailSchema.parse(baseIssueRow);
    expect(minimal.reactions).toEqual([]);
    expect(minimal.duplicates).toEqual([]);

    const nullFields = IssueDetailSchema.parse({
      ...baseIssueRow,
      reactions: null,
      duplicates: null,
    });
    expect(nullFields.reactions).toEqual([]);
    expect(nullFields.duplicates).toEqual([]);

    const populated = IssueDetailSchema.parse({
      ...baseIssueRow,
      reactions: [
        {
          emoji: "👍",
          count: 2,
          actors: [
            { type: "member", id: "u-1" },
            { type: "agent", id: "a-1" },
            { type: "future_bot", id: "x-1" },
          ],
          reacted_by_me: true,
        },
      ],
      duplicates: [
        { id: "issue-9", identifier: "ACM-9", title: "Dup of root", status_key: "cancelled" },
      ],
    });
    expect(populated.reactions).toEqual([
      {
        emoji: "👍",
        count: 2,
        actors: [
          { type: "member", id: "u-1" },
          { type: "agent", id: "a-1" },
          { type: "unknown", id: "x-1" },
        ],
        reactedByMe: true,
      },
    ]);
    expect(populated.duplicates).toEqual([
      { id: "issue-9", identifier: "ACM-9", title: "Dup of root", statusKey: "cancelled" },
    ]);
  });

  it("parses IssueReactionsResponse and IssueSubscriberManageResult with nullish arrays", () => {
    expect(IssueReactionsResponseSchema.parse({ reactions: null })).toEqual({ reactions: [] });
    expect(
      IssueSubscriberManageResultSchema.parse({
        user_id: "u-2",
        subscribed: true,
        subscriber_ids: ["u-1", "u-2"],
      }),
    ).toEqual({
      userId: "u-2",
      subscribed: true,
      subscriberIds: ["u-1", "u-2"],
    });
    expect(
      IssueSubscriberManageResultSchema.parse({
        user_id: "u-2",
        subscribed: false,
        subscriber_ids: null,
      }),
    ).toEqual({
      userId: "u-2",
      subscribed: false,
      subscriberIds: [],
    });
  });

  it("parses Run descendant metadata only when present", () => {
    const plain = RunSchema.parse(baseRunRow);
    expect("issueIdentifier" in plain).toBe(false);
    expect("issueTitle" in plain).toBe(false);
    expect("totalTokens" in plain).toBe(false);

    const desc = RunSchema.parse({
      ...baseRunRow,
      issue_identifier: "ACM-2",
      issue_title: "Subtask",
      total_tokens: 1234,
      cost_usd: 0.42,
    });
    expect(desc.issueIdentifier).toBe("ACM-2");
    expect(desc.issueTitle).toBe("Subtask");
    expect(desc.totalTokens).toBe(1234);
    expect(desc.costUsd).toBe(0.42);
  });
});

describe("issue detail completion API client and realtime sync", () => {
  it("calls issue reactions, subscriber management, and descendant runs/usage endpoints", async () => {
    const requests: Array<{ method: string; url: string; body: unknown }> = [];
    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = typeof input === "string" ? input : input.toString();
      const method = init?.method ?? "GET";
      const body = init?.body ? JSON.parse(String(init.body)) : undefined;
      requests.push({ method, url, body });
      if (url.includes("/reactions")) {
        return Response.json({ reactions: [{ emoji: "👍", count: 1, actors: [], reacted_by_me: true }] });
      }
      if (url.includes("/subscribers/")) {
        return Response.json({ user_id: "u-2", subscribed: method === "PUT", subscriber_ids: method === "PUT" ? ["u-2"] : [] });
      }
      if (url.includes("/runs")) {
        return Response.json({ runs: [{ ...baseRunRow, issue_identifier: "ACM-2", total_tokens: 500 }], next_cursor: null });
      }
      if (url.includes("/usage")) {
        return Response.json({
          totals: { run_count: 1, retry_count: 0, input_tokens: 300, output_tokens: 200, cache_read_tokens: 0, cache_write_tokens: 0, total_tokens: 500, cost_usd: 0.1, cost_missing_runs: 0 },
          by_agent: [],
        });
      }
      return Response.json({});
    });

    const api = createApiClient({
      baseUrl: "http://example.test",
      fetch: fetchMock as unknown as typeof fetch,
      getWorkspaceId: () => "ws-1",
    });

    await api.toggleIssueReaction("ACM-1", "👍");
    await api.removeIssueReaction("ACM-1", "👍");
    await api.addIssueSubscriber("ACM-1", "u-2");
    await api.removeIssueSubscriber("ACM-1", "u-2");
    const runs = await api.listIssueRuns("ACM-1", { includeDescendants: true, limit: 25 });
    const usage = await api.getIssueUsage("ACM-1", { includeDescendants: true });

    expect(runs.runs[0]?.issueIdentifier).toBe("ACM-2");
    expect(usage.totals.totalTokens).toBe(500);
    expect(requests.map(r => [r.method, new URL(r.url).pathname + new URL(r.url).search])).toEqual([
      ["POST", "/api/issues/ACM-1/reactions"],
      ["DELETE", `/api/issues/ACM-1/reactions/${encodeURIComponent("👍")}`],
      ["PUT", "/api/issues/ACM-1/subscribers/u-2"],
      ["DELETE", "/api/issues/ACM-1/subscribers/u-2"],
      ["GET", "/api/issues/ACM-1/runs?limit=25&include_descendants=true"],
      ["GET", "/api/issues/ACM-1/usage?include_descendants=true"],
    ]);
  });

  it("invalidates cached descendant issueUsage queries on child run:changed", () => {
    const client = new QueryClient();
    const key = workKeys.issueUsage("ws-1", "issue-parent", true);
    client.setQueryData(key, {
      totals: { runCount: 1, retryCount: 0, inputTokens: 0, outputTokens: 0, cacheReadTokens: 0, cacheWriteTokens: 0, totalTokens: 0, costUsd: null, costMissingRuns: 1 },
      byAgent: [],
    });
    expect(client.getQueryState(key)?.isInvalidated).toBe(false);

    applyRealtimeEvents(client, "ws-1", [
      {
        type: "run:changed",
        workspace_id: "ws-1",
        actor: null,
        payload: { id: "run-9", issue_id: "issue-child", status: "completed" },
      },
    ]);

    expect(client.getQueryState(key)?.isInvalidated).toBe(true);
  });
});
