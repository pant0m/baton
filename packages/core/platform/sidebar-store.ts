import { createJSONStorage, persist } from "zustand/middleware";
import { createStore } from "zustand/vanilla";
import type { StorageAdapter } from "./storage";

export interface SidebarState {
  collapsed: boolean;
  setCollapsed(collapsed: boolean): void;
  toggle(): void;
}

export function createSidebarStore(storage: StorageAdapter) {
  return createStore<SidebarState>()(
    persist(
      (set) => ({
        collapsed: false,
        setCollapsed: (collapsed) => { set({ collapsed }); },
        toggle: () => { set(state => ({ collapsed: !state.collapsed })); },
      }),
      {
        name: "baton.sidebar",
        storage: createJSONStorage(() => storage),
        partialize: ({ collapsed }) => ({ collapsed }),
        merge: (persisted, current) => ({
          ...current,
          collapsed: persisted !== null && typeof persisted === "object" &&
            "collapsed" in persisted && persisted.collapsed === true,
        }),
      },
    ),
  );
}
