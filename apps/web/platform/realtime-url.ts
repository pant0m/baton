const endpoint = "/api/realtime";

export function realtimeUrl(location: Pick<Location, "protocol" | "host">, workspaceId: string, override?: string) {
  const configured = override && URL.canParse(override) ? new URL(override) : undefined;
  const protocol = location.protocol === "https:" ? "wss:" : "ws:";
  const url = configured && (configured.protocol === "ws:" || configured.protocol === "wss:") && !configured.hash
    ? configured : new URL(`${protocol}//${location.host}${endpoint}`);
  if (url.pathname === "/") url.pathname = endpoint;
  url.searchParams.set("workspace_id", workspaceId);
  return url.href;
}
