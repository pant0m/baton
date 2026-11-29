"use client";

import { createMemoryStorage, createOnboardingGuideStore, type Issue } from "@baton/core";
import { createContext, useContext, useSyncExternalStore, type ComponentType, type ReactNode } from "react";

export type OnboardingGuideStore = ReturnType<typeof createOnboardingGuideStore>;

export interface WorkspaceSetupGuideProps {
  hasAgentTask: boolean;
  autoCollapsed?: boolean;
  starterTodoIssue: Pick<Issue, "id" | "identifier" | "title"> | null;
  assigningIssue: boolean;
  assignError?: string;
  onAssignIssue: (issueId: string, agentId: string) => Promise<void>;
  onOpenSampleTask: (agentId: string) => void;
}

const fallbackStore = createOnboardingGuideStore(createMemoryStorage());
const OnboardingGuideContext = createContext<OnboardingGuideStore>(fallbackStore);
const WorkspaceSetupGuideSlotContext = createContext<ComponentType<WorkspaceSetupGuideProps> | null>(null);

export function OnboardingGuideProvider({
  store,
  renderGuide,
  children,
}: {
  store: OnboardingGuideStore;
  renderGuide?: ComponentType<WorkspaceSetupGuideProps>;
  children: ReactNode;
}) {
  return (
    <OnboardingGuideContext.Provider value={store}>
      <WorkspaceSetupGuideSlotContext.Provider value={renderGuide ?? null}>
        {children}
      </WorkspaceSetupGuideSlotContext.Provider>
    </OnboardingGuideContext.Provider>
  );
}

export function useOnboardingGuide() {
  const store = useContext(OnboardingGuideContext);
  return useSyncExternalStore(store.subscribe, store.getState, store.getInitialState);
}

export function useWorkspaceSetupGuideRenderer() {
  return useContext(WorkspaceSetupGuideSlotContext);
}
