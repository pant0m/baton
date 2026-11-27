import { useSyncExternalStore } from "react";

export type DraftRecoveryNotice = "restored" | "merged";
export type MergeDraftResult = "restored" | "merged" | "unchanged";

export interface ChatDraftState {
  drafts: Readonly<Record<string, string>>;
  recoveredRunIds: Readonly<Record<string, true>>;
  recoveryNotices: Readonly<Record<string, DraftRecoveryNotice | undefined>>;
  setDraft: (chatId: string, body: string) => void;
  clearDraft: (chatId: string) => void;
  mergeRecoveredDraft: (chatId: string, recoveredBody: string) => MergeDraftResult;
  applyRecoveredDraftOnce: (chatId: string, runId: string, recoveredBody: string) => boolean;
  dismissRecoveryNotice: (chatId: string) => void;
  reset: () => void;
}

type Listener = () => void;

export function mergeDraftText(currentDraft: string, recoveredBody: string): {
  text: string;
  outcome: MergeDraftResult;
} {
  if (recoveredBody.length === 0) {
    return { text: currentDraft, outcome: "unchanged" };
  }
  if (currentDraft.trim().length === 0) {
    return { text: recoveredBody, outcome: "restored" };
  }
  if (currentDraft === recoveredBody) {
    return { text: currentDraft, outcome: "unchanged" };
  }
  return { text: `${recoveredBody}\n\n${currentDraft}`, outcome: "merged" };
}

function createChatDraftStore() {
  const listeners = new Set<Listener>();
  let state: ChatDraftState;

  const notify = () => {
    for (const listener of listeners) listener();
  };

  const setState = (updater: Partial<ChatDraftState> | ((current: ChatDraftState) => Partial<ChatDraftState>)) => {
    const patch = typeof updater === "function" ? updater(state) : updater;
    state = { ...state, ...patch };
    notify();
  };

  const setDraft = (chatId: string, body: string) => {
    if ((state.drafts[chatId] ?? "") === body) return;
    setState(current => ({
      drafts: { ...current.drafts, [chatId]: body },
    }));
  };

  const clearDraft = (chatId: string) => {
    const hasDraft = Object.hasOwn(state.drafts, chatId);
    const hasNotice = Object.hasOwn(state.recoveryNotices, chatId);
    if (!hasDraft && !hasNotice) return;
    setState(current => {
      const nextDrafts = { ...current.drafts };
      delete nextDrafts[chatId];
      const nextNotices = { ...current.recoveryNotices };
      delete nextNotices[chatId];
      return { drafts: nextDrafts, recoveryNotices: nextNotices };
    });
  };

  const mergeRecoveredDraft = (chatId: string, recoveredBody: string): MergeDraftResult => {
    const currentText = state.drafts[chatId] ?? "";
    const { text, outcome } = mergeDraftText(currentText, recoveredBody);
    if (outcome === "unchanged") {
      if (recoveredBody.length > 0 && currentText === recoveredBody && !state.recoveryNotices[chatId]) {
        setState(current => ({
          recoveryNotices: { ...current.recoveryNotices, [chatId]: "restored" },
        }));
      }
      return "unchanged";
    }
    setState(current => ({
      drafts: { ...current.drafts, [chatId]: text },
      recoveryNotices: { ...current.recoveryNotices, [chatId]: outcome },
    }));
    return outcome;
  };

  const applyRecoveredDraftOnce = (chatId: string, runId: string, recoveredBody: string): boolean => {
    const recoveryKey = `${chatId}:${runId}`;
    if (state.recoveredRunIds[recoveryKey]) return false;
    const currentText = state.drafts[chatId] ?? "";
    const { text, outcome } = mergeDraftText(currentText, recoveredBody);
    setState(current => ({
      recoveredRunIds: { ...current.recoveredRunIds, [recoveryKey]: true },
      ...(outcome === "unchanged"
        ? {}
        : {
          drafts: { ...current.drafts, [chatId]: text },
          recoveryNotices: { ...current.recoveryNotices, [chatId]: outcome },
        }),
    }));
    return true;
  };

  const dismissRecoveryNotice = (chatId: string) => {
    if (!state.recoveryNotices[chatId]) return;
    setState(current => {
      const nextNotices = { ...current.recoveryNotices };
      delete nextNotices[chatId];
      return { recoveryNotices: nextNotices };
    });
  };

  const reset = () => {
    setState({
      drafts: {},
      recoveredRunIds: {},
      recoveryNotices: {},
    });
  };

  state = {
    drafts: {},
    recoveredRunIds: {},
    recoveryNotices: {},
    setDraft,
    clearDraft,
    mergeRecoveredDraft,
    applyRecoveredDraftOnce,
    dismissRecoveryNotice,
    reset,
  };

  return {
    getState: () => state,
    setState,
    subscribe(listener: Listener) {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
  };
}

export const chatDraftStore = createChatDraftStore();

export function useChatDraftStore<T>(selector: (state: ChatDraftState) => T): T {
  return useSyncExternalStore(
    chatDraftStore.subscribe,
    () => selector(chatDraftStore.getState()),
    () => selector(chatDraftStore.getState()),
  );
}

export function mergeRecoveredDraft(chatId: string, recoveredBody: string): MergeDraftResult {
  return chatDraftStore.getState().mergeRecoveredDraft(chatId, recoveredBody);
}

export function setChatDraft(chatId: string, body: string): void {
  chatDraftStore.getState().setDraft(chatId, body);
}

export function clearChatDraft(chatId: string): void {
  chatDraftStore.getState().clearDraft(chatId);
}

export function resetChatDraftStore(): void {
  chatDraftStore.getState().reset();
}
