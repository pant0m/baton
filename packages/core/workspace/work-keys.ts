import { normalizeChatListFilters, type GetChatInput, type ListChatsInput } from "../chats/schema";
import { normalizeIssueFilters, type IssueListFilters } from "../issues/schema";

import type { IssueRunListFilters, RunListFilters } from "../runs/schema";
import type { UsageRange, UsageScope } from "../usage/schema";

const work = <const T extends string>(wsId: string, resource: T) => ["ws", wsId, resource] as const;

export const workPrefixes = {
  runs: (wsId: string) => work(wsId, "runs"),
  issueRuns: (wsId: string) => work(wsId, "issue-runs"),
  runEvents: (wsId: string) => work(wsId, "run-events"),
  runInputs: (wsId: string) => work(wsId, "run-inputs"),
  runtimes: (wsId: string) => work(wsId, "runtimes"),
  usage: (wsId: string) => work(wsId, "usage"),
  localSkills: (wsId: string) => work(wsId, "local-skills"),
  runtimeModels: (wsId: string) => work(wsId, "runtime-models"),
  runtimeProviders: (wsId: string) => work(wsId, "runtime-providers"),
  agents: (wsId: string) => work(wsId, "agents"),
  agent: (wsId: string) => work(wsId, "agent"),
  squads: (wsId: string) => work(wsId, "squads"),
  squad: (wsId: string) => work(wsId, "squad"),
  chats: (wsId: string) => work(wsId, "chats"),
  chat: (wsId: string) => work(wsId, "chat"),
  chatRunEvents: (wsId: string, chatId?: string) =>
    chatId === undefined ? work(wsId, "chat-run-events") : [...work(wsId, "chat-run-events"), chatId] as const,
  skills: (wsId: string) => work(wsId, "skills"),
  skill: (wsId: string) => work(wsId, "skill"),
  agentSkills: (wsId: string) => work(wsId, "agent-skills"),
  mcpServers: (wsId: string) => work(wsId, "mcp-servers"),
  agentMCPServers: (wsId: string) => work(wsId, "agent-mcp-servers"),
  agentPrivateMCPServers: (wsId: string) => work(wsId, "agent-private-mcp-servers"),
  comments: (wsId: string) => work(wsId, "comments"),
  activities: (wsId: string) => work(wsId, "activities"),
  issueAttachments: (wsId: string) => work(wsId, "issue-attachments"),
  projectResources: (wsId: string) => work(wsId, "project-resources"),
  workflows: (wsId: string) => work(wsId, "workflow"),
  projects: (wsId: string) => work(wsId, "project"),
  issues: (wsId: string) => work(wsId, "issues"),
  issue: (wsId: string) => work(wsId, "issue"),
  issueChildren: (wsId: string) => work(wsId, "issue-children"),
};

export const workKeys = {
  runs: (wsId: string, filters: RunListFilters = {}) => [...workPrefixes.runs(wsId), filters] as const,
  issueRuns: (wsId: string, issueRef: string, filters?: IssueRunListFilters) =>
    [...workPrefixes.issueRuns(wsId), issueRef, ...(filters ? [filters] : [])] as const,
  run: (wsId: string, id: string) => [...work(wsId, "run"), id] as const,
  runEvents: (wsId: string, id: string) => [...workPrefixes.runEvents(wsId), id] as const,
  runInputs: (wsId: string, id: string) => [...workPrefixes.runInputs(wsId), id] as const,
  runUsage: (wsId: string, id: string) => [...work(wsId, "run-usage"), id] as const,
  usageSummary: (wsId: string, range: UsageRange, scope: UsageScope) =>
    [...workPrefixes.usage(wsId), "summary", range, scope] as const,
  usageBudget: (wsId: string) => [...workPrefixes.usage(wsId), "budget"] as const,
  runtimes: workPrefixes.runtimes,
  localSkills: (wsId: string, runtimeId: string) => [...workPrefixes.localSkills(wsId), runtimeId] as const,
  runtimeModels: (wsId: string, runtimeId: string) => [...workPrefixes.runtimeModels(wsId), runtimeId] as const,
  runtimeProviders: (wsId: string, runtimeId: string) => [...workPrefixes.runtimeProviders(wsId), runtimeId] as const,
  agents: (wsId: string, includeArchived = false) => [...workPrefixes.agents(wsId), includeArchived] as const,
  agent: (wsId: string, id: string) => [...workPrefixes.agent(wsId), id] as const,
  squads: (wsId: string, includeArchived = false) => [...workPrefixes.squads(wsId), includeArchived] as const,
  squad: (wsId: string, id: string) => [...workPrefixes.squad(wsId), id] as const,
  chats: (wsId: string, filters: ListChatsInput = {}) => [...workPrefixes.chats(wsId), normalizeChatListFilters(filters)] as const,
  chat: (wsId: string, id: string, options?: GetChatInput) =>
    [...workPrefixes.chat(wsId), id, ...(options && (options.limit !== undefined || options.beforeTurnSeq !== undefined) ? [options] : [])] as const,
  chatRunEvents: (wsId: string, chatId: string, runId: string) => [...workPrefixes.chatRunEvents(wsId, chatId), runId] as const,
  skills: workPrefixes.skills,
  skill: (wsId: string, id: string) => [...workPrefixes.skill(wsId), id] as const,
  agentSkills: (wsId: string, agentId: string) => [...workPrefixes.agentSkills(wsId), agentId] as const,
  mcpServers: workPrefixes.mcpServers,
  agentMCPServers: (wsId: string, agentId: string) => [...workPrefixes.agentMCPServers(wsId), agentId] as const,
  agentPrivateMCPServers: (wsId: string, agentId: string) => [...workPrefixes.agentPrivateMCPServers(wsId), agentId] as const,
  members: (wsId: string) => work(wsId, "members"),
  statuses: (wsId: string) => work(wsId, "statuses"),
  labels: (wsId: string) => work(wsId, "labels"),
  workflows: (wsId: string) => work(wsId, "workflows"),
  workflow: (wsId: string, id: string) => [...workPrefixes.workflows(wsId), id] as const,
  projects: (wsId: string) => work(wsId, "projects"),
  project: (wsId: string, id: string) => [...workPrefixes.projects(wsId), id] as const,
  projectResources: (wsId: string, projectId: string) => [...workPrefixes.projectResources(wsId), projectId] as const,
  issues: (wsId: string, filters: IssueListFilters) => [...workPrefixes.issues(wsId), normalizeIssueFilters(filters)] as const,
  issue: (wsId: string, idOrIdentifier: string) => [...workPrefixes.issue(wsId), idOrIdentifier] as const,
  comments: (wsId: string, issueId: string) => [...workPrefixes.comments(wsId), issueId] as const,
  activities: (wsId: string, issueId: string) => [...workPrefixes.activities(wsId), issueId] as const,
  issueAttachments: (wsId: string, issueId: string) => [...workPrefixes.issueAttachments(wsId), issueId] as const,
  pins: (wsId: string) => work(wsId, "pins"),
  issueChildren: (wsId: string, issueId: string) => [...workPrefixes.issueChildren(wsId), issueId] as const,
};
