import { createJSONStorage, persist } from "zustand/middleware";
import { createStore } from "zustand/vanilla";
import type { StorageAdapter } from "./storage";

export type OnboardingStepKey = "runtime" | "agent" | "task";

export const ONBOARDING_GUIDE_STORAGE_KEY = "baton.onboardingGuide";

export interface OnboardingProgressInput {
  runtimes?: readonly { online: boolean }[];
  agents?: readonly { archivedAt: string | null }[];
  hasAgentTask: boolean;
}

export interface OnboardingProgress {
  runtimeDone: boolean;
  hasOnlineRuntime: boolean;
  agentDone: boolean;
  taskDone: boolean;
  completedCount: number;
  allDone: boolean;
  recommendedStep: OnboardingStepKey;
}

export function evaluateOnboardingProgress(input: OnboardingProgressInput): OnboardingProgress {
  const runtimeDone = (input.runtimes?.length ?? 0) > 0;
  const hasOnlineRuntime = input.runtimes?.some(runtime => runtime.online) ?? false;
  const agentDone = input.agents?.some(agent => agent.archivedAt === null) ?? false;
  const taskDone = input.hasAgentTask;
  const completedCount = (runtimeDone ? 1 : 0) + (agentDone ? 1 : 0) + (taskDone ? 1 : 0);
  const allDone = runtimeDone && agentDone && taskDone;
  const recommendedStep: OnboardingStepKey = !runtimeDone ? "runtime" : !agentDone ? "agent" : "task";

  return {
    runtimeDone,
    hasOnlineRuntime,
    agentDone,
    taskDone,
    completedCount,
    allDone,
    recommendedStep,
  };
}

export interface OnboardingGuideState {
  dismissed: Record<string, boolean>;
  collapsed: Record<string, boolean>;
  dismiss(workspaceId: string): void;
  reopen(workspaceId: string): void;
  reset(workspaceId: string): void;
  setCollapsed(workspaceId: string, collapsed: boolean): void;
}

function parseBooleanRecord(value: unknown): Record<string, boolean> {
  if (value === null || typeof value !== "object" || Array.isArray(value)) return {};
  const record: Record<string, boolean> = {};
  for (const [key, entry] of Object.entries(value)) {
    if (key && key !== "__proto__" && typeof entry === "boolean") {
      record[key] = entry;
    }
  }
  return record;
}

export function createOnboardingGuideStore(storage: StorageAdapter) {
  return createStore<OnboardingGuideState>()(
    persist(
      (set) => ({
        dismissed: {},
        collapsed: {},
        dismiss: (workspaceId) => {
          set(state => ({ dismissed: { ...state.dismissed, [workspaceId]: true } }));
        },
        reopen: (workspaceId) => {
          set(state => ({
            dismissed: { ...state.dismissed, [workspaceId]: false },
            collapsed: { ...state.collapsed, [workspaceId]: false },
          }));
        },
        reset: (workspaceId) => {
          set((state) => {
            const collapsed = { ...state.collapsed };
            delete collapsed[workspaceId];
            return {
              dismissed: { ...state.dismissed, [workspaceId]: false },
              collapsed,
            };
          });
        },
        setCollapsed: (workspaceId, collapsed) => {
          set(state => ({ collapsed: { ...state.collapsed, [workspaceId]: collapsed } }));
        },
      }),
      {
        name: ONBOARDING_GUIDE_STORAGE_KEY,
        storage: createJSONStorage(() => storage),
        partialize: ({ dismissed, collapsed }) => ({ dismissed, collapsed }),
        merge: (persisted, current) => {
          const valid = persisted !== null && typeof persisted === "object";
          return {
            ...current,
            dismissed: valid && "dismissed" in persisted ? parseBooleanRecord(persisted.dismissed) : {},
            collapsed: valid && "collapsed" in persisted ? parseBooleanRecord(persisted.collapsed) : {},
          };
        },
      },
    ),
  );
}
