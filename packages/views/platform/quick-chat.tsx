"use client";

import { createContext, useCallback, useContext, useMemo, useRef, useState, type ComponentType, type ReactNode } from "react";
import { useWorkspace } from "./workspace-guard";

export interface QuickChatOpenOptions {
  /** Jump straight into this conversation. */
  chatId?: string;
  /** Show the agent picker with this agent suggested first. */
  agentId?: string;
  /** Open directly on the workspace's Chief of Staff (`isChiefOfStaff`) conversation. */
  chief?: boolean;
  /** Prefill the composer draft once the conversation opens. */
  prefill?: string;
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
  openDrawer: (options?: QuickChatOpenOptions) => void;
  closeDrawer: () => void;
  toggleDrawer: () => void;
  /** Switch the open drawer to a conversation, or back to the agent picker with `undefined`. */
  selectChat: (chatId: string | undefined) => void;
  clearTargetChief: () => void;
  consumePrefill: (prefillId: number) => void;
}

export interface ChiefSplitPaneProps {
  onClose: () => void;
}

interface QuickChatState {
  workspaceId: string;
  open: boolean;
  chatId?: string;
  preselectedAgentId?: string;
  targetChief: boolean;
  pendingPrefill?: QuickChatPrefill;
}

const QuickChatContext = createContext<QuickChatValue | null>(null);
const ChiefSplitSlotContext = createContext<ComponentType<ChiefSplitPaneProps> | null>(null);

/** Floating quick-chat drawer state and Chief split renderer slot for the current workspace. */
export function QuickChatProvider({
  renderChiefSplit,
  children,
}: {
  renderChiefSplit?: ComponentType<ChiefSplitPaneProps>;
  children: ReactNode;
}) {
  const workspace = useWorkspace();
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
    setState(prev => {
      if (options.chatId) {
        return {
          ...prev,
          open: true,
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
          chatId: undefined,
          preselectedAgentId: options.agentId,
          targetChief: false,
          ...(prefill ? { pendingPrefill: prefill } : {}),
        };
      }
      return {
        ...prev,
        open: true,
        ...(prefill ? { pendingPrefill: prefill } : {}),
      };
    });
  }, []);

  const closeDrawer = useCallback(() => setState(prev => ({ ...prev, open: false, targetChief: false })), []);
  const toggleDrawer = useCallback(() => setState(prev => ({ ...prev, open: !prev.open, targetChief: false })), []);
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
    openDrawer,
    closeDrawer,
    toggleDrawer,
    selectChat,
    clearTargetChief,
    consumePrefill,
  }), [
    current.open,
    current.chatId,
    current.preselectedAgentId,
    current.targetChief,
    current.pendingPrefill,
    openDrawer,
    closeDrawer,
    toggleDrawer,
    selectChat,
    clearTargetChief,
    consumePrefill,
  ]);

  return (
    <QuickChatContext.Provider value={value}>
      <ChiefSplitSlotContext.Provider value={renderChiefSplit ?? null}>
        {children}
      </ChiefSplitSlotContext.Provider>
    </QuickChatContext.Provider>
  );
}

/** The quick-chat drawer controls, or `null` when rendered outside the app shell (e.g. standalone tests). */
export function useQuickChat(): QuickChatValue | null {
  return useContext(QuickChatContext);
}

/** Renderer slot for the embedded Chief of Staff split pane on the issues board. */
export function useChiefSplitRenderer(): ComponentType<ChiefSplitPaneProps> | null {
  return useContext(ChiefSplitSlotContext);
}
