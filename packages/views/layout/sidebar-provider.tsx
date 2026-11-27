"use client";

import type { createSidebarStore } from "@baton/core";
import { createContext, useContext, useSyncExternalStore, type ReactNode } from "react";

type SidebarStore = ReturnType<typeof createSidebarStore>;
const SidebarContext = createContext<SidebarStore | null>(null);

export function SidebarProvider({ store, children }: { store: SidebarStore; children: ReactNode }) {
  return <SidebarContext.Provider value={store}>{children}</SidebarContext.Provider>;
}

export function useSidebar() {
  const store = useContext(SidebarContext);
  if (!store) throw new Error("SidebarProvider is required");
  return useSyncExternalStore(store.subscribe, store.getState, store.getInitialState);
}
