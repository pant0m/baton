// @vitest-environment node
import { QueryClient, type QueryKey } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, test } from "vitest";
import {
  adoptCommentRevision, adoptIssueText, authKeys, cacheSavedAgent, invalidateAccessTokens, invalidateGraphViews,
  invalidateIssueActivities, invalidateIssueReviewState, invalidateIssueViews, notificationKeys, primeIssueDetail,
  refreshAgentPrivateMCPServers, refreshAgentSkills, refreshIssueSummons, refreshIssueTypes, refreshMCPServers,
  refreshMessagingChannels,
  refreshNotificationPreferences, refreshProjectResources, refreshReviewDiff, refreshSquadActiveGraph,
  refreshSubtaskGraph, refreshWebhooks, refreshWorkspaceCodeSettings, refreshWorkspaceRepositories, setCachedMe,
  tokenKeys, upsertCachedIssueView, workKeys,
  type Agent, type CommentList, type IssueDetail, type Me, type SavedIssueView, type SavedIssueViewList,
} from "../index";

const ws = "ws-1";
const other = "ws-2";
let client: QueryClient;

beforeEach(() => {
  client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
});
afterEach(() => client.clear());

function seed(...keys: QueryKey[]) {
  for (const key of keys) client.setQueryData(key, { seeded: true });
}
const stale = (key: QueryKey) => client.getQueryState(key)?.isInvalidated;

test("invalidateIssueReviewState marks reviews, issues, and the issue's activities stale", async () => {
  const touched = [
    workKeys.issueReviews(ws, "issue-1"), workKeys.myIssueReviews(ws, "user-1"), workKeys.issue(ws, "APP-1"),
    workKeys.issues(ws, {}), workKeys.activities(ws, "issue-1"),
  ];
  const untouched = [workKeys.activities(ws, "issue-2"), workKeys.comments(ws, "issue-1"), workKeys.issue(other, "APP-1")];
  seed(...touched, ...untouched);
  await invalidateIssueReviewState(client, ws, "issue-1");
  for (const key of touched) expect(stale(key), JSON.stringify(key)).toBe(true);
  for (const key of untouched) expect(stale(key), JSON.stringify(key)).toBe(false);
});

test("exact refresh helpers mark only their own key stale", async () => {
  const cases: Array<[() => Promise<void>, QueryKey, QueryKey]> = [
    [() => refreshAgentSkills(client, ws, "agent-1"), workKeys.agentSkills(ws, "agent-1"), workKeys.agentSkills(ws, "agent-2")],
    [() => refreshAgentPrivateMCPServers(client, ws, "agent-1"), workKeys.agentPrivateMCPServers(ws, "agent-1"),
      workKeys.agentPrivateMCPServers(other, "agent-1")],
    [() => refreshProjectResources(client, ws, "project-1"), workKeys.projectResources(ws, "project-1"),
      workKeys.projectResources(ws, "project-2")],
    [() => invalidateIssueActivities(client, ws, "issue-1"), workKeys.activities(ws, "issue-1"), workKeys.activities(ws, "issue-2")],
    [() => invalidateIssueViews(client, ws, "project-1"), workKeys.issueViews(ws, "project-1"), workKeys.issueViews(ws)],
    [() => refreshWebhooks(client, ws), workKeys.webhooks(ws), workKeys.webhooks(other)],
    [() => refreshWorkspaceCodeSettings(client, ws), workKeys.codeSettings(ws), workKeys.codeSettings(other)],
    [() => refreshWorkspaceRepositories(client, ws), workKeys.workspaceRepositories(ws), workKeys.workspaceRepositories(other)],
    [() => refreshNotificationPreferences(client), notificationKeys.preferences, authKeys.me],
    [() => refreshMessagingChannels(client, ws), workKeys.messagingChannels(ws, "agent-1"), workKeys.messagingChannels(other, "agent-1")],
    [() => refreshReviewDiff(client, ws, "issue-1", "rev-1"), workKeys.reviewDiff(ws, "issue-1", "rev-1"),
      workKeys.reviewDiff(ws, "issue-1", "rev-2")],
    [() => refreshSubtaskGraph(client, ws, "issue-1"), workKeys.issueSubtaskGraph(ws, "issue-1"),
      workKeys.issueSubtaskGraph(ws, "issue-2")],
    [() => refreshSquadActiveGraph(client, ws, "squad-1"), workKeys.squadActiveGraph(ws, "squad-1"),
      workKeys.squadActiveGraph(ws, "squad-2")],
    [() => refreshIssueTypes(client, ws), workKeys.issueTypes(ws), workKeys.issueTypes(other)],
    [() => refreshIssueSummons(client, ws, "issue-1"), workKeys.issueSummons(ws, "issue-1"),
      workKeys.issueSummons(ws, "issue-2")],
    [() => invalidateAccessTokens(client), tokenKeys.all, authKeys.me],
  ];
  for (const [refresh, key, neighbour] of cases) {
    seed(key, neighbour);
    await refresh();
    expect(stale(key), JSON.stringify(key)).toBe(true);
    expect(stale(neighbour), JSON.stringify(neighbour)).toBe(false);
  }
});

test("refreshMCPServers refreshes agent bindings only after an edit", async () => {
  const list = workKeys.mcpServers(ws);
  const binding = workKeys.agentMCPServers(ws, "agent-1");
  seed(list, binding);
  await refreshMCPServers(client, ws);
  expect([stale(list), stale(binding)]).toEqual([true, false]);
  seed(list, binding);
  await refreshMCPServers(client, ws, { edited: true });
  expect([stale(list), stale(binding)]).toEqual([true, true]);
});

test("cacheSavedAgent writes the detail and refetches only while the dialog is current", async () => {
  const saved = { id: "agent-1", name: "Saved" } as Agent;
  seed(workKeys.agents(ws, false), workKeys.agents(ws, true), workKeys.agentPromptRevisions(ws, "agent-1"),
    workKeys.agentPromptRevision(ws, "agent-1", 1));
  await cacheSavedAgent(client, ws, saved, () => false);
  expect(client.getQueryData(workKeys.agent(ws, "agent-1"))).toBe(saved);
  expect(stale(workKeys.agents(ws, false))).toBe(true);
  expect(stale(workKeys.agents(ws, true))).toBe(true);
  expect(stale(workKeys.agent(ws, "agent-1"))).toBe(true);
  expect(stale(workKeys.agentPromptRevisions(ws, "agent-1"))).toBe(true);
  expect(stale(workKeys.agentPromptRevision(ws, "agent-1", 1))).toBe(false);
});

test("primeIssueDetail seeds another reference without replacing a cached snapshot", () => {
  const issue = { id: "issue-1", identifier: "APP-1", revision: 2 } as IssueDetail;
  primeIssueDetail(client, ws, "APP-1", issue);
  expect(client.getQueryData(workKeys.issue(ws, "APP-1"))).toBe(issue);
  primeIssueDetail(client, ws, "APP-1", { ...issue, revision: 3 });
  expect(client.getQueryData(workKeys.issue(ws, "APP-1"))).toBe(issue);
});

test("adoptIssueText keeps newer snapshots and refetches every reference", () => {
  const older = { id: "issue-1", identifier: "APP-1", title: "Old", description: "old", revision: 1 } as IssueDetail;
  const newer = { ...older, title: "Newer", revision: 9 };
  client.setQueryData(workKeys.issue(ws, "issue-1"), older);
  client.setQueryData(workKeys.issue(ws, "APP-1"), newer);
  adoptIssueText(client, ws, ["issue-1", "APP-1", "APP-1"], { title: "Server", description: "server", revision: 5 });
  expect(client.getQueryData<IssueDetail>(workKeys.issue(ws, "issue-1"))).toMatchObject({ title: "Server", description: "server", revision: 1 });
  expect(client.getQueryData<IssueDetail>(workKeys.issue(ws, "APP-1"))).toBe(newer);
  expect(stale(workKeys.issue(ws, "issue-1"))).toBe(true);
  expect(stale(workKeys.issue(ws, "APP-1"))).toBe(true);
});

test("adoptCommentRevision updates only the edited comment unless the cache is newer", () => {
  const key = workKeys.comments(ws, "issue-1");
  const list = { truncated: false, comments: [
    { id: "c1", body: "a", revision: 1 }, { id: "c2", body: "b", revision: 1 },
  ] } as unknown as CommentList;
  client.setQueryData(key, list);
  adoptCommentRevision(client, ws, "issue-1", "c1", { body: "server", revision: 3 });
  expect(client.getQueryData<CommentList>(key)?.comments.map(({ id, body }) => [id, body])).toEqual([["c1", "server"], ["c2", "b"]]);
  adoptCommentRevision(client, ws, "issue-1", "c1", { body: "stale", revision: 2 });
  expect(client.getQueryData<CommentList>(key)?.comments[0]?.body).toBe("server");
  expect(stale(key)).toBe(true);
});

test("upsertCachedIssueView adds or replaces a view in a cached page list", () => {
  const key = workKeys.issueViews(ws, "project-1");
  const view = (id: string, name: string) => ({ id, name }) as SavedIssueView;
  upsertCachedIssueView(client, ws, "project-1", view("v1", "One"));
  expect(client.getQueryData(key)).toBeUndefined();
  client.setQueryData<SavedIssueViewList>(key, { views: [view("v1", "One")] });
  upsertCachedIssueView(client, ws, "project-1", view("v1", "Renamed"));
  upsertCachedIssueView(client, ws, "project-1", view("v2", "Two"));
  expect(client.getQueryData<SavedIssueViewList>(key)?.views.map(({ name }) => name)).toEqual(["Renamed", "Two"]);
});

test("setCachedMe writes the account query", () => {
  const me = { user: { id: "user-1" }, workspaces: [] } as unknown as Me;
  setCachedMe(client, me);
  expect(client.getQueryData(authKeys.me)).toBe(me);
});

test("invalidateGraphViews marks both subtask and squad active graphs stale in the workspace", async () => {
  const subtask = workKeys.issueSubtaskGraph(ws, "issue-1");
  const squad = workKeys.squadActiveGraph(ws, "squad-1");
  const otherSubtask = workKeys.issueSubtaskGraph(other, "issue-1");
  seed(subtask, squad, otherSubtask);
  await invalidateGraphViews(client, ws);
  expect([stale(subtask), stale(squad), stale(otherSubtask)]).toEqual([true, true, false]);
});
