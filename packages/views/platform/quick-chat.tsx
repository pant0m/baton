"use client";

import { createContext, useCallback, useContext, useMemo, useRef, useState, type ReactNode } from "react";
import { useIsGuest, useWorkspace } from "./workspace-guard";

export interface QuickChatOpenOptions {
  /** Jump straight into this conversation. */
  chatId?: string;
  /** Show the agent picker with this agent suggested first. */
  agentId?: string;
  /** Open directly on the workspace's Chief of Staff (`isChiefOfStaff`) conversation. */
  chief?: boolean;
  /** Prefill the composer draft once the conversation opens. */
  prefill?: string;
  /** Distance from the viewport's right edge to the control that opened the drawer; wide windows open it above that control. */
  anchorRight?: number;
}

export interface QuickChatPrefill {
  id: number;
  text: string;
}

export interface QuickChatValue {
  open: boolean;
  chatId: string | undefined;
  preselectedAgentId: string | undefined;
  targetChief: boolean;
  pendingPrefill: QuickChatPrefill | undefined;
  anchorRight: number | undefined;
  openDrawer: (options?: QuickChatOpenOptions) => void;
  closeDrawer: () => void;
  toggleDrawer: () => void;
  /** Open the drawer on a new chat, or close it when it already shows one. */
  startNewChat: (anchorRight?: number) => void;
  /** Open the drawer on a conversation, or close it when it already shows that one. */
  toggleChat: (chatId: string, anchorRight?: number) => void;
  /** Switch the open drawer to a conversation, or back to the agent picker with `undefined`. */
  selectChat: (chatId: string | undefined) => void;
  clearTargetChief: () => void;
  consumePrefill: (prefillId: number) => void;
}

interface QuickChatState {
  workspaceId: string;
  open: boolean;
  chatId?: string;
  preselectedAgentId?: string;
  targetChief: boolean;
  pendingPrefill?: QuickChatPrefill;
  anchorRight?: number;
}

const QuickChatContext = createContext<QuickChatValue | null>(null);

/** Floating quick-chat drawer state for the current workspace. */
export function QuickChatProvider({ children }: { children: ReactNode }) {
  const workspace = useWorkspace();
  // Chats are for members, so a guest gets no drawer and every "ask" entry point hides itself.
  const guest = useIsGuest();
  const prefillSeqRef = useRef(0);
  const [state, setState] = useState<QuickChatState>({
    workspaceId: workspace.id,
    open: false,
    targetChief: false,
  });
  // Reset during render instead of keying the provider, so the pages below are not remounted.
  const current = state.workspaceId === workspace.id
    ? state
    : { workspaceId: workspace.id, open: false, targetChief: false };
  if (current !== state) setState(current);

  const openDrawer = useCallback((options: QuickChatOpenOptions = {}) => {
    const prefill = options.prefill !== undefined
      ? { id: ++prefillSeqRef.current, text: options.prefill }
      : undefined;
    const anchorRight = options.anchorRight;
    setState(prev => {
      if (options.chatId) {
        return {
          ...prev,
          open: true,
          anchorRight,
          chatId: options.chatId,
          preselectedAgentId: undefined,
          targetChief: false,
          ...(prefill ? { pendingPrefill: prefill } : {}),
        };
      }
      if (options.chief) {
        return {
          ...prev,
          open: true,
          anchorRight,
          chatId: undefined,
          preselectedAgentId: undefined,
          targetChief: true,
          ...(prefill ? { pendingPrefill: prefill } : {}),
        };
      }
      if (options.agentId) {
        return {
          ...prev,
          open: true,
          anchorRight,
          chatId: undefined,
          preselectedAgentId: options.agentId,
          targetChief: false,
          ...(prefill ? { pendingPrefill: prefill } : {}),
        };
      }
      return {
        ...prev,
        open: true,
          anchorRight,
        ...(prefill ? { pendingPrefill: prefill } : {}),
      };
    });
  }, []);

  const closeDrawer = useCallback(() => setState(prev => ({ ...prev, open: false, targetChief: false })), []);
  const toggleDrawer = useCallback(() => setState(prev => (
    prev.open ? { ...prev, open: false, targetChief: false } : { ...prev, open: true, targetChief: false, anchorRight: undefined }
  )), []);
  const startNewChat = useCallback((anchorRight?: number) => setState(prev => (
    prev.open && !prev.chatId && !prev.targetChief
      ? { ...prev, open: false }
      : { ...prev, open: true, chatId: undefined, preselectedAgentId: undefined, targetChief: false, anchorRight }
  )), []);
  const toggleChat = useCallback((chatId: string, anchorRight?: number) => setState(prev => (
    prev.open && prev.chatId === chatId && !prev.targetChief
      ? { ...prev, open: false }
      : { ...prev, open: true, chatId, preselectedAgentId: undefined, targetChief: false, anchorRight }
  )), []);
  const selectChat = useCallback((chatId: string | undefined) => {
    setState(prev => ({
      ...prev,
      chatId,
      targetChief: false,
      preselectedAgentId: chatId ? undefined : prev.preselectedAgentId,
    }));
  }, []);
  const clearTargetChief = useCallback(() => setState(prev => ({ ...prev, targetChief: false })), []);
  const consumePrefill = useCallback((prefillId: number) => {
    setState(prev => (prev.pendingPrefill?.id === prefillId ? { ...prev, pendingPrefill: undefined } : prev));
  }, []);

  const value = useMemo<QuickChatValue>(() => ({
    open: current.open,
    chatId: current.chatId,
    preselectedAgentId: current.preselectedAgentId,
    targetChief: current.targetChief,
    pendingPrefill: current.pendingPrefill,
    anchorRight: current.anchorRight,
    openDrawer,
    closeDrawer,
    toggleDrawer,
    startNewChat,
    toggleChat,
    selectChat,
    clearTargetChief,
    consumePrefill,
  }), [
    current.open,
    current.chatId,
    current.preselectedAgentId,
    current.targetChief,
    current.pendingPrefill,
    current.anchorRight,
    openDrawer,
    closeDrawer,
    toggleDrawer,
    startNewChat,
    toggleChat,
    selectChat,
    clearTargetChief,
    consumePrefill,
  ]);

  return (
    <QuickChatContext.Provider value={guest ? null : value}>
      {children}
    </QuickChatContext.Provider>
  );
}

/** The quick-chat drawer controls, or `null` for a guest or outside the app shell (e.g. standalone tests). */
export function useQuickChat(): QuickChatValue | null {
  return useContext(QuickChatContext);
}
