// @vitest-environment node
import { MutationObserver, QueryClient, type QueryKey } from "@tanstack/react-query";
import { beforeEach, expect, test, vi } from "vitest";
import { ActivityListSchema } from "../activities/schema";
import { createApiClient } from "../api/index";
import { applyRealtimeEvents } from "../realtime/sync";
import { workKeys } from "../workspace/work-keys";
import {
  IssueSummonListSchema,
  IssueSummonSchema,
  issueSummonBody,
  issueSummonsQueryOptions,
  parseIssueSummonResponse,
  useSummonIssueMutation,
} from "./index";

let queryClient: QueryClient;

vi.mock("@tanstack/react-query", async (importOriginal) => ({
  ...await importOriginal<typeof import("@tanstack/react-query")>(),
  useQueryClient: () => queryClient,
  useMutation: (options: ConstructorParameters<typeof MutationObserver>[1]) => ({
    mutateAsync: new MutationObserver(queryClient, options).mutate,
  }),
}));

const ws = "ws-1";
const now = "2026-12-01T11:00:00Z";

const wireSummon = {
  id: "sum-1",
  issue_id: "issue-1",
  chat_id: "chat-1",
  chat_title: "BAT-12 · Architect",
  target: { type: "agent", id: "agent-arch" },
  summoned_by: "user-1",
  prompt_preview: "Help design the caching layer",
  initial_run_id: "run-1",
  latest_run_id: "run-2",
  latest_run_status: "running",
  created_at: now,
};

beforeEach(() => {
  queryClient = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
});

test("IssueSummonSchema and IssueSummonListSchema map wire fields and apply defaults", () => {
  const parsed = IssueSummonSchema.parse(wireSummon);
  expect(parsed).toEqual({
    id: "sum-1",
    issueId: "issue-1",
    chatId: "chat-1",
    chatTitle: "BAT-12 · Architect",
    target: { type: "agent", id: "agent-arch" },
    summonedBy: "user-1",
    promptPreview: "Help design the caching layer",
    initialRunId: "run-1",
    latestRunId: "run-2",
    latestRunStatus: "running",
    createdAt: now,
  });

  expect(IssueSummonListSchema.parse({ summons: [wireSummon] })).toEqual({ summons: [parsed] });
  expect(IssueSummonListSchema.parse({ summons: null })).toEqual({ summons: [] });
  expect(parseIssueSummonResponse({ summon: wireSummon })).toEqual(parsed);
  expect(parseIssueSummonResponse(wireSummon)).toEqual(parsed);

  const sparse = IssueSummonSchema.parse({
    id: "sum-2",
    issue_id: "issue-1",
    chat_id: "chat-2",
    target: { type: "squad", id: "squad-1" },
    summoned_by: "user-1",
    created_at: now,
  });
  expect(sparse).toEqual({
    id: "sum-2",
    issueId: "issue-1",
    chatId: "chat-2",
    chatTitle: "",
    target: { type: "squad", id: "squad-1" },
    summonedBy: "user-1",
    promptPreview: "",
    initialRunId: null,
    latestRunId: null,
    latestRunStatus: "",
    createdAt: now,
  });
});

test("listIssueSummons, summonIssueCollaborator, and useSummonIssueMutation send expected requests and invalidate caches", async () => {
  expect(issueSummonBody({
    target: { type: "agent", id: "agent-arch" },
    prompt: "Check migration safety",
  })).toEqual({
    target: { type: "agent", id: "agent-arch" },
    prompt: "Check migration safety",
  });

  const fetch = vi.fn<typeof globalThis.fetch>()
    .mockResolvedValueOnce(Response.json({ summons: [wireSummon] }))
    .mockResolvedValueOnce(Response.json(wireSummon, { status: 201 }));
  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => ws, getCsrfToken: () => "csrf" });

  const list = await queryClient.fetchQuery(issueSummonsQueryOptions(api, ws, "BAT-12"));
  expect(list.summons).toHaveLength(1);
  expect(fetch.mock.calls[0]?.[0]).toBe("https://baton.test/api/issues/BAT-12/summons");

  const summonKeyId = workKeys.issueSummons(ws, "issue-1");
  const summonKeyRef = workKeys.issueSummons(ws, "BAT-12");
  const actKeyId = workKeys.activities(ws, "issue-1");
  const actKeyRef = workKeys.activities(ws, "BAT-12");
  const chatsKey = workKeys.chats(ws);
  const otherWsKey = workKeys.issueSummons("ws-other", "issue-1");
  const allKeys: QueryKey[] = [summonKeyId, summonKeyRef, actKeyId, actKeyRef, chatsKey, otherWsKey];
  for (const key of allKeys) queryClient.setQueryData(key, "cached");

  const created = await useSummonIssueMutation(api, ws).mutateAsync({
    issueId: "BAT-12",
    input: { target: { type: "agent", id: "agent-arch" }, prompt: "Help design the caching layer" },
  });
  expect(created.chatId).toBe("chat-1");
  expect(fetch.mock.calls[1]?.[0]).toBe("https://baton.test/api/issues/BAT-12/summon");
  expect(fetch.mock.calls[1]?.[1]?.method).toBe("POST");
  expect(JSON.parse(String(fetch.mock.calls[1]?.[1]?.body))).toEqual({
    target: { type: "agent", id: "agent-arch" },
    prompt: "Help design the caching layer",
  });

  expect(allKeys.filter((key) => queryClient.getQueryState(key)?.isInvalidated)).toEqual([
    summonKeyId,
    summonKeyRef,
    actKeyId,
    actKeyRef,
    chatsKey,
  ]);
});

test("issue_summoned activity parses and chat run realtime events invalidate issueSummons", () => {
  const activities = ActivityListSchema.parse({
    activities: [{
      id: "63a17227-fce8-456a-84c3-e97cecc7e1b6",
      issue_id: "issue-1",
      actor: { type: "member", id: "user-1" },
      created_at: now,
      action: "issue_summoned",
      details: {
        summon_id: "sum-1",
        chat_id: "chat-1",
        run_id: "run-1",
        target_type: "squad",
        target_id: "squad-1",
      },
    }],
  });
  expect(activities.activities).toMatchObject([{
    action: "issue_summoned",
    issueId: "issue-1",
    details: {
      summon_id: "sum-1",
      chat_id: "chat-1",
      run_id: "run-1",
      target_type: "squad",
      target_id: "squad-1",
    },
  }]);

  const summonKey = workKeys.issueSummons(ws, "issue-1");
  const otherWsSummonKey = workKeys.issueSummons("ws-other", "issue-1");
  queryClient.setQueryData(summonKey, { summons: [] });
  queryClient.setQueryData(otherWsSummonKey, { summons: [] });

  applyRealtimeEvents(queryClient, ws, [{
    type: "run:changed",
    workspace_id: ws,
    actor: null,
    payload: { id: "run-1", scope: "chat", chat_id: "chat-1", status: "completed" },
  }]);

  expect(queryClient.getQueryState(summonKey)?.isInvalidated).toBe(true);
  expect(queryClient.getQueryState(otherWsSummonKey)?.isInvalidated).toBe(false);
});
