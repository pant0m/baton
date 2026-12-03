"use client";

import { RealtimeProvider } from "@baton/views/platform/realtime";
import type { ReactNode } from "react";
import { realtimeUrl } from "./realtime-url";

function getUrl(workspaceId: string) {
  return realtimeUrl(window.location, workspaceId, process.env.NEXT_PUBLIC_BATON_REALTIME_URL);
}

export function WebRealtime({ children }: { children: ReactNode }) {
  return <RealtimeProvider getUrl={getUrl}>{children}</RealtimeProvider>;
}
