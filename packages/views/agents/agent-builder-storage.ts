import {
  clearAgentBuilderSession, readAgentBuilderSession, writeAgentBuilderSession, type AgentBuilderScope, type AgentBuilderSession,
} from "@baton/core";
import { useMemo } from "react";
import { useAuth } from "../platform/auth-context";
import { localBrowserStorage } from "../platform/local-storage";
import { useWorkspace } from "../platform/workspace-guard";

export type AgentBuilderStorage = {
  read: () => AgentBuilderSession | null;
  write: (session: AgentBuilderSession) => void;
  clear: () => void;
};

export function agentBuilderStorage(scope: AgentBuilderScope): AgentBuilderStorage {
  return {
    read: () => readAgentBuilderSession(localBrowserStorage, scope),
    write: session => writeAgentBuilderSession(localBrowserStorage, scope, session),
    clear: () => clearAgentBuilderSession(localBrowserStorage, scope),
  };
}

/** The unfinished builder session of the signed-in member in the current workspace. */
export function useAgentBuilderStorage(): AgentBuilderStorage {
  const { me } = useAuth();
  const { id: workspaceId } = useWorkspace();
  const userId = me.user.id;
  return useMemo(() => agentBuilderStorage({ userId, workspaceId }), [userId, workspaceId]);
}
