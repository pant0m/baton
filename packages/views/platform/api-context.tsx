"use client";

import type { ApiClient } from "@baton/core";
import { createContext, useContext, type ReactNode } from "react";

const ApiContext = createContext<ApiClient | null>(null);

export function ApiProvider({ api, children }: { api: ApiClient; children: ReactNode }) {
  return <ApiContext.Provider value={api}>{children}</ApiContext.Provider>;
}

export function useOptionalApi(): ApiClient | null {
  return useContext(ApiContext);
}

export function useApi(): ApiClient {
  const api = useContext(ApiContext);
  if (!api) throw new Error("ApiProvider is required");
  return api;
}
