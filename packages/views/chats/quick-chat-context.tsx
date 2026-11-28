"use client";

import { createContext, useCallback, useContext, useMemo, useState, type ReactNode } from "react";
import { useWorkspace } from "../platform/workspace-guard";

export interface QuickChatOpenOptions {
  /** Jump straight into this conversation. */
  chatId?: string;
  /** Show the agent picker with this agent suggested first. */
  agentId?: string;
}

export interface QuickChatValue {
  open: boolean;
  chatId: string | undefined;
  preselectedAgentId: string | undefined;
  openDrawer: (options?: QuickChatOpenOptions) => void;
  closeDrawer: () => void;
  toggleDrawer: () => void;
  /** Switch the open drawer to a conversation, or back to the agent picker with `undefined`. */
  selectChat: (chatId: string | undefined) => void;
}

interface QuickChatState {
  workspaceId: string;
  open: boolean;
  chatId?: string;
  preselectedAgentId?: string;
}

const QuickChatContext = createContext<QuickChatValue | null>(null);

/** Floating quick-chat drawer state for the current workspace; switching workspaces starts fresh. */
export function QuickChatProvider({ children }: { children: ReactNode }) {
  const workspace = useWorkspace();
  const [state, setState] = useState<QuickChatState>({ workspaceId: workspace.id, open: false });
  // Reset during render instead of keying the provider, so the pages below are not remounted.
  const current = state.workspaceId === workspace.id ? state : { workspaceId: workspace.id, open: false };
  if (current !== state) setState(current);

  const openDrawer = useCallback((options: QuickChatOpenOptions = {}) => {
    setState(prev => {
      if (options.chatId) return { ...prev, open: true, chatId: options.chatId, preselectedAgentId: undefined };
      if (options.agentId) return { ...prev, open: true, chatId: undefined, preselectedAgentId: options.agentId };
      return { ...prev, open: true };
    });
  }, []);
  const closeDrawer = useCallback(() => setState(prev => ({ ...prev, open: false })), []);
  const toggleDrawer = useCallback(() => setState(prev => ({ ...prev, open: !prev.open })), []);
  const selectChat = useCallback((chatId: string | undefined) => {
    setState(prev => ({ ...prev, chatId, preselectedAgentId: chatId ? undefined : prev.preselectedAgentId }));
  }, []);

  const value = useMemo<QuickChatValue>(() => ({
    open: current.open,
    chatId: current.chatId,
    preselectedAgentId: current.preselectedAgentId,
    openDrawer,
    closeDrawer,
    toggleDrawer,
    selectChat,
  }), [current.open, current.chatId, current.preselectedAgentId, openDrawer, closeDrawer, toggleDrawer, selectChat]);

  return <QuickChatContext.Provider value={value}>{children}</QuickChatContext.Provider>;
}

/** The quick-chat drawer controls, or `null` when rendered outside the app shell (e.g. standalone tests). */
export function useQuickChat(): QuickChatValue | null {
  return useContext(QuickChatContext);
}
