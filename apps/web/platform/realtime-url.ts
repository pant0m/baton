const endpoint = "/api/realtime";
const reportedOverrides = new Set<string>();

function configuredUrl(override: string) {
  const url = URL.canParse(override) ? new URL(override) : undefined;
  let reason: string;
  if (!url) reason = "expected an absolute URL";
  else if (url.protocol !== "ws:" && url.protocol !== "wss:") reason = "expected ws: or wss:";
  else if (url.href.includes("#")) reason = "fragments are not supported";
  else return url;

  if (!reportedOverrides.has(override)) {
    reportedOverrides.add(override);
    console.error(`Ignoring NEXT_PUBLIC_BATON_REALTIME_URL (${reason}).`);
  }
}


export function realtimeUrl(location: Pick<Location, "protocol" | "host">, workspaceId: string, override?: string) {
  const protocol = location.protocol === "https:" ? "wss:" : "ws:";
  const configured = override === undefined ? undefined : configuredUrl(override);
  const url = configured ?? new URL(`${protocol}//${location.host}${endpoint}`);
  if (url.pathname === "/") url.pathname = endpoint;
  url.searchParams.set("workspace_id", workspaceId);
  return url.href;
}
