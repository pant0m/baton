import { expect, test } from "vitest";
import {
  chatRunEventsKeyIds, issueListKeyFilters, workKeyEntityId, workKeyResource, workKeys, workKeyWorkspaceId, workPrefixes,
  workspaceKey,
} from "./work-keys";

const ws = "ws-1";

// Every builder after the workspace ID, so a new builder without a row here fails the completeness checks below.
const keyArgs: { [K in keyof typeof workKeys]: Parameters<(typeof workKeys)[K]> extends [string, ...infer Rest] ? Rest : never } = {
  messageDraft: ["member-1", "draft-1"],
  messagingBindings: ["member-1"],
  runs: [{ status: "queued" }],
  issueRuns: ["APP-1", { status: "running" }],
  issueRunsInfinite: ["APP-1"],
  issueRunsAll: ["APP-1", { status: "queued" }],
  run: ["run-1"],
  issueUsage: ["APP-1"],
  agentWorkload: [],
  runEvents: ["run-1"],
  runInputs: ["run-1"],
  runUsage: ["run-1"],
  runCompare: ["run-1", "run-2"],
  usageSummary: ["7d", "issue"],
  usageBudget: [],
  runtimes: [],
  localSkills: ["runtime-1"],
  runtimeModels: ["runtime-1"],
  runtimeProviders: ["runtime-1"],
  runtimeProfiles: [],
  agents: [true],
  agent: ["agent-1"],
  squads: [false],
  squad: ["squad-1"],
  squadBriefPreview: ["squad-1"],
  squadActiveGraph: ["squad-1"],
  chats: [{ includeArchived: true }],
  chatSummary: [],
  chatPinnedAgents: [],
  chatsInfinite: [{}],
  chat: ["chat-1", { limit: 20 }],
  chatRunEvents: ["chat-1", "run-1"],
  chatIssueReceipt: ["user-1", "chat-1", "message-1", "issue-1"],
  skills: [],
  skill: ["skill-1"],
  skillRevisions: ["skill-1"],
  skillRevision: ["skill-1", 2],
  agentSkills: ["agent-1"],
  agentPromptRevisions: ["agent-1"],
  agentPromptRevision: ["agent-1", 3],
  apps: ["user-1"],
  mcpServers: [],
  agentMCPServers: ["agent-1"],
  agentPrivateMCPServers: ["agent-1"],
  members: [],
  departureImpact: ["member"],
  memberOverview: ["user-1"],
  guestProjects: ["user-1"],
  invites: [],
  statuses: [],
  labels: [],
  issueTypes: [],
  issueProperties: [],
  webhooks: [],
  codeSettings: [],
  workspaceRepositories: [],
  messagingChannels: ["agent-1"],
  workflows: [],
  workflow: ["workflow-1"],
  projects: [],
  project: ["project-1"],
  projectResources: ["project-1"],
  issues: [{ statusKey: ["todo"] }],
  issue: ["APP-1"],
  issueSearch: ["login", 8],
  comments: ["issue-1"],
  commentRoutingPreview: ["issue-1", "Please continue", "root"],
  activities: ["issue-1"],
  issueAttachments: ["issue-1"],
  attachmentPreview: ["attachment-1"],
  attachmentText: ["attachment-1"],
  pins: [],
  issueViews: ["project-1"],
  issueView: ["view-1"],
  issueDependencies: ["issue-1"],
  issueDependenciesAmong: [["issue-1", "issue-2"]],
  issueSubtaskGraph: ["issue-1"],
  issueChildren: ["issue-1"],
  issueReviews: ["issue-1"],
  myIssueReviews: ["user-1"],
  reviewDiff: ["issue-1", "rev-1"],
  issuePullRequests: ["issue-1"],
  issueEnvironments: ["issue-1"],
  issueEnvironmentLogs: ["issue-1", "env-1"],
  issueDeliverables: ["issue-1"],
  issuePeerAsks: ["issue-1"],
  issueSummons: ["issue-1"],
  issueWakeups: ["issue-1"],
  chatWakeups: ["chat-1"],
  docs: [{ projectId: "project-1", includeArchived: true }],
  doc: ["doc-1"],
  docFolders: [],
  docRevisions: ["doc-1"],
  docComments: ["doc-1"],
  docDiscussionRuns: ["doc-1"],
  inbox: ["inbox"],
  inboxCount: [],
  plugins: [],
  pluginPages: [],
  pluginData: ["plugin", "key", "project"],
  issueAggregate: [{ groupBy: "status" }],
  pluginCatalog: [],
  agentPlugins: ["agent-1"],
  quickActions: [],
  autopilots: [],
  autopilotRuns: ["ap-1"],
  workspaceSearch: ["auth", "all", 24],
  chatSuggestions: ["chat-1"],
  dashboardSummary: ["30d", "project-1"],
  runtimeMetrics: ["runtime-1", 180, "machine"],
  modelPricing: [],
  securityEncryption: [],
  projectMembers: ["project-1"],
  projectActivities: ["project-1"],
  projectSubscription: ["project-1"],
  projectProgress: ["project-1"],
  projectFolders: [],
};

const buildKey = (name: keyof typeof workKeys, wsId = ws) =>
  (workKeys[name] as (wsId: string, ...args: unknown[]) => readonly unknown[])(wsId, ...keyArgs[name]);

test("every workKeys builder has a test row", () => {
  expect(Object.keys(keyArgs).sort()).toEqual(Object.keys(workKeys).sort());
});

test.each(Object.keys(workKeys) as (keyof typeof workKeys)[])("workKeys.%s starts with [\"ws\", wsId, resource]", name => {
  const key = buildKey(name);
  expect(key.slice(0, 2)).toEqual(["ws", ws]);
  expect(typeof key[2]).toBe("string");
  expect(workKeyWorkspaceId(key)).toBe(ws);
  expect(buildKey(name, "ws-2").slice(0, 2)).toEqual(["ws", "ws-2"]);
});

test.each(Object.keys(workPrefixes) as (keyof typeof workPrefixes)[])("workPrefixes.%s starts with [\"ws\", wsId, resource]", name => {
  const prefix = workPrefixes[name](ws);
  expect(prefix.slice(0, 2)).toEqual(["ws", ws]);
  expect(typeof prefix[2]).toBe("string");
});

test("keys sit under their prefixes", () => {
  const under = (key: readonly unknown[], prefix: readonly unknown[]) => expect(key.slice(0, prefix.length)).toEqual(prefix);
  under(workKeys.issue(ws, "APP-1"), workPrefixes.issue(ws));
  under(workKeys.issues(ws, {}), workPrefixes.issues(ws));
  under(workKeys.issueSearch(ws, "q", 8), workPrefixes.issueSearch(ws));
  under(workKeys.issueReviews(ws, "issue-1"), workPrefixes.issueReviews(ws));
  under(workKeys.myIssueReviews(ws, "user-1"), workPrefixes.issueReviews(ws));
  under(workKeys.reviewDiff(ws, "issue-1", "rev-1"), workPrefixes.issueReviews(ws));
  under(workKeys.issueSubtaskGraph(ws, "issue-1"), workPrefixes.issueSubtaskGraph(ws));
  under(workKeys.squadActiveGraph(ws, "squad-1"), workPrefixes.squadActiveGraph(ws));
  under(workKeys.chatIssueReceipt(ws, "u", "c", "m", null), workPrefixes.chatIssueReceipts(ws));
  under(workKeys.chatRunEvents(ws, "chat-1", "run-1"), workPrefixes.chatRunEvents(ws, "chat-1"));
  under(workKeys.chatsInfinite(ws), workKeys.chats(ws));
  under(workKeys.issueRunsInfinite(ws, "APP-1"), workKeys.issueRuns(ws, "APP-1"));
  under(workKeys.workflow(ws, "workflow-1"), workPrefixes.workflow(ws));
  under(workKeys.project(ws, "project-1"), workPrefixes.project(ws));
  under(workKeys.guestProjects(ws, "user-1"), workPrefixes.guestProjects(ws));
  under(workKeys.messagingChannels(ws, "agent-1"), workPrefixes.messagingChannels(ws));
  under(workKeys.messagingChannels(ws), workPrefixes.messagingChannels(ws));
  under(workKeys.inbox(ws, "inbox"), workPrefixes.inbox(ws));
  under(workKeys.inbox(ws, "snoozed"), workPrefixes.inbox(ws));
  under(workKeys.inboxCount(ws), workPrefixes.inbox(ws));
  under(workKeys.agentPlugins(ws, "agent-1"), workPrefixes.agentPlugins(ws));
  under(workKeys.issuePullRequests(ws, "issue-1"), workPrefixes.issuePullRequests(ws));
  under(workKeys.issueEnvironments(ws, "issue-1"), workPrefixes.issueEnvironments(ws));
  under(workKeys.issueEnvironmentLogs(ws, "issue-1", "env-1"), workPrefixes.issueEnvironments(ws));
  under(workKeys.issueEnvironmentLogs(ws, "issue-1", "env-1"), workKeys.issueEnvironments(ws, "issue-1"));
  under(workKeys.issueDeliverables(ws, "issue-1"), workPrefixes.issueDeliverables(ws));
  under(workKeys.issuePeerAsks(ws, "issue-1"), workPrefixes.issuePeerAsks(ws));
  under(workKeys.docs(ws, { projectId: "project-1" }), workPrefixes.docs(ws));
  under(workKeys.doc(ws, "doc-1"), workPrefixes.doc(ws));
  under(workKeys.docRevisions(ws, "doc-1"), workPrefixes.docRevisions(ws));
  under(workKeys.skillRevision(ws, "skill-1", 2), workKeys.skillRevisions(ws, "skill-1"));
  under(workKeys.skillRevisions(ws, "skill-1"), workPrefixes.skillRevisions(ws));
  under(workKeys.agentPromptRevision(ws, "agent-1", 3), workKeys.agentPromptRevisions(ws, "agent-1"));
  under(workKeys.agentPromptRevisions(ws, "agent-1"), workPrefixes.agentPromptRevisions(ws));
  under(workKeys.docComments(ws, "doc-1"), workPrefixes.docComments(ws));
  under(workKeys.runtimeProfiles(ws), workPrefixes.runtimeProfiles(ws));
  under(workKeys.issueSummons(ws, "issue-1"), workPrefixes.issueSummons(ws));
  under(workKeys.issueWakeups(ws, "issue-1"), workPrefixes.issueWakeups(ws));
  under(workKeys.chatWakeups(ws, "chat-1"), workPrefixes.chatWakeups(ws));
  under(workKeys.issueTypes(ws), workPrefixes.issueTypes(ws));
  under(workKeys.autopilotRuns(ws, "ap-1"), workPrefixes.autopilotRuns(ws));
  under(workKeys.workspaceSearch(ws, "auth", "doc", 10), workPrefixes.workspaceSearch(ws));
  under(workKeys.chatSuggestions(ws, "chat-1"), workPrefixes.chatSuggestions(ws));
  under(workKeys.dashboardSummary(ws, "7d", "project-1"), workPrefixes.dashboard(ws));
  under(workKeys.runtimeMetrics(ws, "runtime-1", 182, "machine"), workPrefixes.runtimeMetrics(ws));
  under(workKeys.modelPricing(ws), workPrefixes.modelPricing(ws));
  under(workKeys.securityEncryption(ws), workPrefixes.securityEncryption(ws));
  under(workKeys.projectMembers(ws, "project-1"), workPrefixes.projectMembers(ws));
  under(workKeys.projectSubscription(ws, "project-1"), workPrefixes.projectSubscription(ws));
  // Search results are not issue lists: list predicates read every key under workPrefixes.issues as filters.
  expect(workPrefixes.issueSearch(ws)).not.toEqual(workPrefixes.issues(ws));
});

test("workspaceKey is the root of every work key", () => {
  expect(workspaceKey(ws)).toEqual(["ws", ws]);
});

test("workKeyWorkspaceId and workKeyResource reject keys outside the workspace key space", () => {
  expect(workKeyWorkspaceId(["me"])).toBeUndefined();
  expect(workKeyWorkspaceId(["tokens"])).toBeUndefined();
  expect(workKeyWorkspaceId(["ws", 1])).toBeUndefined();
  expect(workKeyResource(["me", "x", "issue"])).toBeUndefined();
  expect(workKeyResource(workKeys.agentSkills(ws, "agent-1"))).toBe("agent-skills");
  expect(workKeyResource(workspaceKey(ws))).toBeUndefined();
});

test("workKeyEntityId reads the entity of detail keys", () => {
  expect(workKeyEntityId(workKeys.issue(ws, "APP-1"))).toBe("APP-1");
  expect(workKeyEntityId(workKeys.issueChildren(ws, "issue-1"))).toBe("issue-1");
  expect(workKeyEntityId(workKeys.issueRuns(ws, "APP-1", { status: "queued" }))).toBe("APP-1");
  expect(workKeyEntityId(workKeys.project(ws, "project-1"))).toBe("project-1");
  expect(workKeyEntityId(workKeys.workflow(ws, "workflow-1"))).toBe("workflow-1");
  expect(workKeyEntityId(workKeys.projects(ws))).toBeUndefined();
  expect(workKeyEntityId(workKeys.agents(ws, true))).toBeUndefined();
  expect(workKeyEntityId(["other", ws, "issue", "APP-1"])).toBeUndefined();
});

test("issueListKeyFilters reads the normalized filters of issue lists", () => {
  const filters = issueListKeyFilters(workKeys.issues(ws, { statusKey: ["todo"], projectId: "project-1" }));
  expect(filters).toMatchObject({ statusKey: ["todo"], projectId: "project-1" });
  expect(issueListKeyFilters(workKeys.issues(ws, {})).statusKey).toEqual([]);
});

test("chatRunEventsKeyIds reads chat run event keys only", () => {
  expect(chatRunEventsKeyIds(workKeys.chatRunEvents(ws, "chat-1", "run-1"))).toEqual({ chatId: "chat-1", runId: "run-1" });
  expect(chatRunEventsKeyIds(workPrefixes.chatRunEvents(ws, "chat-1"))).toBeUndefined();
  expect(chatRunEventsKeyIds(workKeys.runEvents(ws, "run-1"))).toBeUndefined();
  expect(chatRunEventsKeyIds(["ws", ws, "chat-run-events", "chat-1", 4])).toBeUndefined();
});
