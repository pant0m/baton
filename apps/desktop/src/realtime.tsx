import { RealtimeProvider } from "@baton/views";
import type { ReactNode } from "react";

function getRealtimeUrl(workspaceId: string): string {
  const origin = window.location.origin;
  const wsOrigin = origin.startsWith("https://")
    ? `wss://${origin.slice("https://".length)}`
    : origin.startsWith("http://")
      ? `ws://${origin.slice("http://".length)}`
      : `ws://${window.location.host}`;
  return `${wsOrigin}/api/realtime?workspace_id=${encodeURIComponent(workspaceId)}`;
}

export function DesktopRealtime({ children }: { children: ReactNode }) {
  return <RealtimeProvider getUrl={getRealtimeUrl}>{children}</RealtimeProvider>;
}
