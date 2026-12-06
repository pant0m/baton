import { membersQueryOptions } from "@baton/core";
import { useQuery } from "@tanstack/react-query";
import { useApi } from "../platform/api-context";
import { useAuth } from "../platform/auth-context";
import { useWorkspace } from "../platform/workspace-guard";
import { findById } from "../shared/actor-directory";
import { useAgentWorkload } from "../shared/agent-workload";
import { useWorkspaceAgents } from "../shared/actor-options";
import { useRuntimes } from "../shared/runtime-display";
import type { ChatExecutorContext } from "./chat-composer";

/** Loads what the executor disclosure needs: agents, runtimes and members, plus their loading state. */
export function useChatExecutorData() {
  const api = useApi();
  const workspace = useWorkspace();
  const { me } = useAuth();
  const agentsQuery = useWorkspaceAgents();
  const runtimesQuery = useRuntimes();
  const membersQuery = useQuery(membersQueryOptions(api, workspace.id));
  const agents = agentsQuery.data?.agents;
  const runtimes = runtimesQuery.data?.runtimes;
  const hasUnsharedBoundAgent = Boolean(runtimes && agents?.some(agent => agent.runtimeId && !findById(runtimes, agent.runtimeId)));
  const workload = useAgentWorkload(hasUnsharedBoundAgent);
  const executorContext: ChatExecutorContext = {
    workload,
    agentsPending: agentsQuery.isPending,
    agentsError: agentsQuery.isError,
    runtimesPending: runtimesQuery.isPending,
    runtimesError: runtimesQuery.isError,
    membersPending: membersQuery.isPending,
    membersError: membersQuery.isError,
    membersTruncated: membersQuery.data?.truncated ?? false,
    currentUser: me.user,
  };
  return {
    agentsQuery, runtimesQuery, membersQuery, executorContext,
    agents, runtimes, members: membersQuery.data?.members,
  };
}
