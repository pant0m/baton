"use client";

import type { createLastWorkspaceStore } from "@baton/core";
import { createContext, useContext, type ReactNode } from "react";

type Store = ReturnType<typeof createLastWorkspaceStore>;
const LastWorkspaceContext = createContext<Store | null>(null);

export function LastWorkspaceProvider({ store, children }: { store: Store; children: ReactNode }) {
  return <LastWorkspaceContext.Provider value={store}>{children}</LastWorkspaceContext.Provider>;
}

export function useLastWorkspace() {
  const store = useContext(LastWorkspaceContext);
  if (!store) throw new Error("LastWorkspaceProvider is required");
  return store;
}
