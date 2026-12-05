"use client";

import { PersonalRealtimeProvider, RealtimeProvider } from "@baton/views/platform/realtime";
import type { ReactNode } from "react";
import { realtimeUrl } from "./realtime-url";

function getUrl(workspaceId: string | null) {
  return realtimeUrl(window.location, workspaceId, process.env.NEXT_PUBLIC_BATON_REALTIME_URL);
}

export function WebPersonalRealtime({ children }: { children: ReactNode }) {
  return <PersonalRealtimeProvider getUrl={() => getUrl(null)}>{children}</PersonalRealtimeProvider>;
}

export function WebRealtime({ children }: { children: ReactNode }) {
  return <RealtimeProvider getUrl={getUrl}>{children}</RealtimeProvider>;
}
