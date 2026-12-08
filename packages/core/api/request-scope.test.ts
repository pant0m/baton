// @vitest-environment node
import { QueryClient, type QueryFunctionContext } from "@tanstack/react-query";
import { afterEach, expect, test, vi } from "vitest";
import {
  activeIssueRunsQueryOptions, activitiesQueryOptions, agentMCPServersQueryOptions, agentPluginsQueryOptions,
  agentPrivateMCPServersQueryOptions, agentQueryOptions, agentSkillsQueryOptions, agentsQueryOptions,
  agentWorkloadQueryOptions, autopilotRunsQueryOptions, autopilotsQueryOptions, chatIssueReceiptQueryOptions,
  chatQueryOptions, chatsInfiniteQueryOptions, chatsQueryOptions, chatSuggestionsQueryOptions, commentsQueryOptions, createApiClient,
  dashboardSummaryQueryOptions, docCommentsQueryOptions, docQueryOptions, docRevisionsQueryOptions, docsQueryOptions,
  encryptionStatusQueryOptions, inboxCountQueryOptions, inboxQueryOptions, issueAttachmentsQueryOptions, issueChildrenQueryOptions, issueDeliverablesQueryOptions,
  issueDependenciesAmongQueryOptions, issueDependenciesQueryOptions, issuePeerAsksQueryOptions,
  issuePullRequestsQueryOptions, issueQueryOptions, issueReviewsQuery, issueRunsInfiniteQueryOptions,
  issueRunsQueryOptions, issueSearchQueryOptions, issuesQueryOptions, issueSummonsQueryOptions,
  issueTypesQueryOptions, issueUsageQueryOptions, labelsQueryOptions,
  localSkillsQueryOptions, mcpServersQueryOptions, membersQueryOptions, messagingChannelsQueryOptions, modelPricingQueryOptions, myReviewsQuery,
  pinsQueryOptions, pluginCatalogQueryOptions, pluginsQueryOptions, projectMembersQueryOptions, projectQueryOptions, projectResourcesQueryOptions, projectSubscriptionQueryOptions,
  projectsQueryOptions, quickActionsQueryOptions, reviewDiffQueryOptions, runCompareQueryOptions, runInputsQueryOptions,
  runQueryOptions, runsQueryOptions, runtimeMetricsQueryOptions, runtimesQueryOptions, runUsageQueryOptions, savedIssueViewQueryOptions,
  savedIssueViewsQueryOptions, skillQueryOptions, skillsQueryOptions, squadActiveGraphQueryOptions, squadQueryOptions,
  squadsQueryOptions, statusesQueryOptions, subtaskGraphQueryOptions, usageBudgetQueryOptions, usageSummaryQueryOptions,
  webhooksQueryOptions, workflowQueryOptions, workflowsQueryOptions, workspaceCodeSettingsQueryOptions,
  workspaceRepositoriesQueryOptions, workspaceSearchQueryOptions, type ApiClient,
} from "../index";

const ws = "ws-explicit";
const client = new QueryClient();
afterEach(() => client.clear());

/** An API whose every method records its calls and resolves a page-shaped value. */
function recordingApi() {
  const calls = new Map<string, unknown[][]>();
  const api = new Proxy({} as ApiClient, {
    get: (_, method: string) => (...args: unknown[]) => {
      calls.set(method, [...calls.get(method) ?? [], args]);
      return Promise.resolve({ runs: [], issueId: null });
    },
  });
  return { api, calls };
}

type Options = { queryKey: readonly unknown[]; queryFn?: unknown; initialPageParam?: unknown };

const queries: Array<[string, (api: ApiClient) => Options, string]> = [
  ["members", api => membersQueryOptions(api, ws), "listMembers"],
  ["statuses", api => statusesQueryOptions(api, ws), "listStatuses"],
  ["labels", api => labelsQueryOptions(api, ws), "listLabels"],
  ["issue types", api => issueTypesQueryOptions(api, ws), "listIssueTypes"],
  ["webhooks", api => webhooksQueryOptions(api, ws), "listWebhooks"],
  ["workspace code settings", api => workspaceCodeSettingsQueryOptions(api, ws), "getWorkspaceCodeSettings"],
  ["workspace repositories", api => workspaceRepositoriesQueryOptions(api, ws), "listWorkspaceRepositories"],
  ["messaging channels", api => messagingChannelsQueryOptions(api, ws), "listMessagingChannels"],
  ["agent messaging channels", api => messagingChannelsQueryOptions(api, ws, "agent-1"), "listMessagingChannels"],
  ["workflows", api => workflowsQueryOptions(api, ws), "listWorkflows"],
  ["workflow", api => workflowQueryOptions(api, ws, "workflow-1"), "getWorkflow"],
  ["projects", api => projectsQueryOptions(api, ws), "listProjects"],
  ["project", api => projectQueryOptions(api, ws, "project-1"), "getProject"],
  ["project resources", api => projectResourcesQueryOptions(api, ws, "project-1"), "listProjectResources"],
  ["issues", api => issuesQueryOptions(api, ws, { statusKey: "todo" }), "listIssues"],
  ["issue search", api => issueSearchQueryOptions(api, ws, "login", 8), "listIssues"],
  ["issue", api => issueQueryOptions(api, ws, "APP-1"), "getIssue"],
  ["issue children", api => issueChildrenQueryOptions(api, ws, "issue-1"), "listChildren"],
  ["issue dependencies", api => issueDependenciesQueryOptions(api, ws, "issue-1"), "listIssueDependencies"],
  ["issue dependencies among", api => issueDependenciesAmongQueryOptions(api, ws, ["issue-1", "issue-2"]), "listIssueDependenciesAmong"],
  ["issue subtask graph", api => subtaskGraphQueryOptions(api, ws, "issue-1"), "getIssueSubtaskGraph"],
  ["issue reviews", api => issueReviewsQuery(api, ws, "issue-1"), "listIssueReviews"],
  ["my reviews", api => myReviewsQuery(api, ws, "user-1"), "listMyReviews"],
  ["review diff", api => reviewDiffQueryOptions(api, ws, "issue-1", "rev-1"), "getReviewDiff"],
  ["comments", api => commentsQueryOptions(api, ws, "issue-1"), "listComments"],
  ["activities", api => activitiesQueryOptions(api, ws, "issue-1"), "listActivities"],
  ["attachments", api => issueAttachmentsQueryOptions(api, ws, "issue-1"), "listIssueAttachments"],
  ["pins", api => pinsQueryOptions(api, ws), "listPins"],
  ["saved views", api => savedIssueViewsQueryOptions(api, ws, "project-1"), "listIssueViews"],
  ["saved view", api => savedIssueViewQueryOptions(api, ws, "view-1"), "getIssueView"],
  ["runtimes", api => runtimesQueryOptions(api, ws), "listRuntimes"],
  ["local skills", api => localSkillsQueryOptions(api, ws, "runtime-1"), "listRuntimeLocalSkills"],
  ["runs", api => runsQueryOptions(api, ws), "listRuns"],
  ["issue runs", api => issueRunsQueryOptions(api, ws, "APP-1"), "listIssueRuns"],
  ["issue runs pages", api => issueRunsInfiniteQueryOptions(api, ws, "APP-1"), "listIssueRuns"],
  ["active issue runs", api => activeIssueRunsQueryOptions(api, ws, "APP-1", "running"), "listIssueRuns"],
  ["run", api => runQueryOptions(api, ws, "run-1"), "getRun"],
  ["run inputs", api => runInputsQueryOptions(api, ws, "run-1"), "listRunInputs"],
  ["run usage", api => runUsageQueryOptions(api, ws, "run-1"), "getRunUsage"],
  ["run compare", api => runCompareQueryOptions(api, ws, "run-1", "run-2"), "compareRuns"],
  ["usage summary", api => usageSummaryQueryOptions(api, ws, { range: "7d", scope: "issue" }), "getUsageSummary"],
  ["usage budget", api => usageBudgetQueryOptions(api, ws), "getUsageBudget"],
  ["issue usage", api => issueUsageQueryOptions(api, ws, "APP-1"), "getIssueUsage"],
  ["agents", api => agentsQueryOptions(api, ws, { includeArchived: true }), "listAgents"],
  ["agent", api => agentQueryOptions(api, ws, "agent-1"), "getAgent"],
  ["agent workload", api => agentWorkloadQueryOptions(api, ws), "getAgentWorkload"],
  ["squads", api => squadsQueryOptions(api, ws), "listSquads"],
  ["squad", api => squadQueryOptions(api, ws, "squad-1"), "getSquad"],
  ["squad active graph", api => squadActiveGraphQueryOptions(api, ws, "squad-1"), "getSquadActiveGraph"],
  ["chats", api => chatsQueryOptions(api, ws), "listChats"],
  ["chat pages", api => chatsInfiniteQueryOptions(api, ws), "listChats"],
  ["chat", api => chatQueryOptions(api, ws, "chat-1"), "getChat"],
  ["chat issue receipt", api => chatIssueReceiptQueryOptions(api, ws, {
    userId: "user-1", chatId: "chat-1", messageId: "message-1", issueId: "issue-1",
  }), "getChatIssueReceipt"],
  ["skills", api => skillsQueryOptions(api, ws), "listSkills"],
  ["skill", api => skillQueryOptions(api, ws, "skill-1"), "getSkill"],
  ["agent skills", api => agentSkillsQueryOptions(api, ws, "agent-1"), "listAgentSkills"],
  ["MCP servers", api => mcpServersQueryOptions(api, ws), "listMCPServers"],
  ["agent MCP servers", api => agentMCPServersQueryOptions(api, ws, "agent-1"), "listAgentMCPServers"],
  ["agent private MCP servers", api => agentPrivateMCPServersQueryOptions(api, ws, "agent-1"), "listAgentPrivateMCPServers"],
  ["inbox", api => inboxQueryOptions(api, ws), "listInbox"],
  ["inbox count", api => inboxCountQueryOptions(api, ws), "getInboxCount"],
  ["inbox snoozed", api => inboxQueryOptions(api, ws, "snoozed"), "listInbox"],
  ["plugins", api => pluginsQueryOptions(api, ws), "listPlugins"],
  ["plugin catalog", api => pluginCatalogQueryOptions(api, ws), "listPluginCatalog"],
  ["agent plugins", api => agentPluginsQueryOptions(api, ws, "agent-1"), "listAgentPlugins"],
  ["issue pull requests", api => issuePullRequestsQueryOptions(api, ws, "issue-1"), "listIssuePullRequests"],
  ["issue deliverables", api => issueDeliverablesQueryOptions(api, ws, "issue-1"), "listIssueDeliverables"],
  ["issue peer asks", api => issuePeerAsksQueryOptions(api, ws, "issue-1"), "listIssuePeerAsks"],
  ["issue summons", api => issueSummonsQueryOptions(api, ws, "issue-1"), "listIssueSummons"],
  ["docs", api => docsQueryOptions(api, ws, { projectId: "project-1", includeArchived: true }), "listDocs"],
  ["doc", api => docQueryOptions(api, ws, "doc-1"), "getDoc"],
  ["doc revisions", api => docRevisionsQueryOptions(api, ws, "doc-1"), "listDocRevisions"],
  ["doc comments", api => docCommentsQueryOptions(api, ws, "doc-1"), "listDocComments"],
  ["quick actions", api => quickActionsQueryOptions(api, ws), "listQuickActions"],
  ["autopilots", api => autopilotsQueryOptions(api, ws), "listAutopilots"],
  ["autopilot runs", api => autopilotRunsQueryOptions(api, ws, "ap-1"), "listAutopilotRuns"],
  ["workspace search", api => workspaceSearchQueryOptions(api, ws, { q: "auth", category: "doc", limit: 12 }), "searchWorkspace"],
  ["chat suggestions", api => chatSuggestionsQueryOptions(api, ws, "chat-1"), "listChatSuggestions"],
  ["dashboard summary", api => dashboardSummaryQueryOptions(api, ws, { range: "30d", projectId: "project-1" }), "getDashboardSummary"],
  ["runtime metrics", api => runtimeMetricsQueryOptions(api, ws, "runtime-1", { days: 182, scope: "machine" }), "getRuntimeMetrics"],
  ["model pricing", api => modelPricingQueryOptions(api, ws), "listModelPricing"],
  ["encryption status", api => encryptionStatusQueryOptions(api, ws), "getEncryptionStatus"],
  ["project members", api => projectMembersQueryOptions(api, ws, "project-1"), "listProjectMembers"],
  ["project subscription", api => projectSubscriptionQueryOptions(api, ws, "project-1"), "getProjectSubscription"],
];

test.each(queries)("the %s query passes its workspace and abort signal to the API", async (_, build, method) => {
  const { api, calls } = recordingApi();
  const options = build(api);
  const signal = new AbortController().signal;
  const queryFn = options.queryFn as (context: Partial<QueryFunctionContext>) => Promise<unknown>;
  await queryFn({ queryKey: options.queryKey, signal, client, pageParam: options.initialPageParam, meta: undefined });
  const recorded = calls.get(method);
  expect(recorded, method).toBeDefined();
  for (const args of recorded!) expect(args.at(-1)).toEqual({ workspaceId: ws, signal });
  expect(options.queryKey.slice(0, 2)).toEqual(["ws", ws]);
});

test("an explicit workspace overrides the current workspace header and the signal aborts the fetch", async () => {
  const fetch = vi.fn<typeof globalThis.fetch>(async () => Response.json({ labels: [] }));
  const api = createApiClient({ baseUrl: "", fetch, getWorkspaceId: () => "ws-current" });
  const controller = new AbortController();

  await api.listLabels({ workspaceId: ws, signal: controller.signal });
  const [, init] = fetch.mock.calls[0]!;
  expect(new Headers(init?.headers).get("X-Workspace-ID")).toBe(ws);
  expect(init?.signal).toBe(controller.signal);

  await api.listLabels();
  expect(new Headers(fetch.mock.calls[1]![1]?.headers).get("X-Workspace-ID")).toBe("ws-current");

  await api.listLabels({ workspaceId: null });
  expect(new Headers(fetch.mock.calls[2]![1]?.headers).has("X-Workspace-ID")).toBe(false);
});

test("a query aborted on unmount aborts its in-flight request", async () => {
  const fetch = vi.fn<typeof globalThis.fetch>((_, init) => new Promise((_resolve, reject) => {
    init?.signal?.addEventListener("abort", () => reject(init.signal?.reason));
  }));
  const api = createApiClient({ baseUrl: "", fetch, getWorkspaceId: () => "ws-current" });
  const pending = client.fetchQuery(projectsQueryOptions(api, ws)).catch((error: unknown) => error);
  await vi.waitFor(() => expect(fetch).toHaveBeenCalledOnce());
  await client.cancelQueries({ queryKey: ["ws", ws] });
  await pending;
  expect(fetch.mock.calls[0]![1]?.signal?.aborted).toBe(true);
  expect(new Headers(fetch.mock.calls[0]![1]?.headers).get("X-Workspace-ID")).toBe(ws);
});

test("workspace deletion submits the exact slug under the requested workspace and validates success", async () => {
  const fetch = vi.fn<typeof globalThis.fetch>()
    .mockImplementationOnce(async () => Response.json({ deleted: true }))
    .mockImplementationOnce(async () => Response.json({ deleted: false }));
  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => "ws-current" });

  await expect(api.deleteWorkspace("acme", { workspaceId: ws })).resolves.toEqual({ deleted: true });
  const [url, request] = fetch.mock.calls[0]!;
  expect(url).toBe("https://baton.test/api/workspace");
  expect(request?.method).toBe("DELETE");
  expect(request?.body).toBe(JSON.stringify({ confirm_slug: "acme" }));
  expect(new Headers(request?.headers).get("X-Workspace-ID")).toBe(ws);

  await expect(api.deleteWorkspace("acme")).rejects.toThrow();
});
