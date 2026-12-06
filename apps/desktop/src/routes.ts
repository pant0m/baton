/**
 * A page inside a workspace, resolved from the path segments after the workspace slug.
 * "home" is the workspace root; "unknown" is a path no page claims.
 */
export type WorkspaceRoute =
  | { page: "home" | "unknown" }
  | { page: "issues" | "views" | "inbox" | "myIssues" | "reviews" | "projects" | "agents" | "squads" | "skills" | "apps" }
  | { page: "runtimes" | "members" | "usage" | "dashboard" | "runCompare" | "settings" }
  | { page: "messagingBind" }
  | { page: "messageDraft"; id: string }
  | { page: "pluginPage"; pluginId: string; pageId: string }
  | { page: "issue"; issue: string }
  | { page: "project" | "agent" | "squad" | "skill" | "member" | "run"; id: string }
  | { page: "chats"; id?: string }
  | { page: "docs"; docId?: string }
  | { page: "docHistory"; docId: string };

export function decodeSegment(segment: string): string {
  try {
    return decodeURIComponent(segment);
  } catch {
    return segment;
  }
}

const listPages = {
  apps: "apps",
  inbox: "inbox",
  views: "views",
  "my-issues": "myIssues",
  reviews: "reviews",
  runtimes: "runtimes",
  usage: "usage",
  dashboard: "dashboard",
} as const;

const listAndDetailPages = {
  members: ["members", "member"],
  projects: ["projects", "project"],
  agents: ["agents", "agent"],
  squads: ["squads", "squad"],
  skills: ["skills", "skill"],
} as const;

function own<T extends object>(table: T, key: string): key is Extract<keyof T, string> {
  return Object.hasOwn(table, key);
}

/** Resolves the path segments after the workspace slug to the page the desktop app shows for them. */
export function workspaceRouteOf(rest: readonly string[]): WorkspaceRoute {
  const [section, param, extra] = rest;
  const unknown: WorkspaceRoute = { page: "unknown" };

  if (section === undefined) return { page: "home" };
  if (section === "settings") return { page: "settings" };
  if (section === "docs" && param !== undefined && extra === "history" && rest.length === 3) {
    return { page: "docHistory", docId: decodeSegment(param) };
  }
  if (section === "x" && param && extra && rest.length === 3) {
    return { page: "pluginPage", pluginId: decodeSegment(param), pageId: decodeSegment(extra) };
  }
  if (extra !== undefined) return unknown;

  if (section === "messaging" && param === "bind") return { page: "messagingBind" };
  if (section === "message-drafts" && param) return { page: "messageDraft", id: decodeSegment(param) };

  if (own(listPages, section)) return param === undefined ? { page: listPages[section] } : unknown;
  if (own(listAndDetailPages, section)) {
    const [list, detail] = listAndDetailPages[section];
    return param === undefined ? { page: list } : { page: detail, id: decodeSegment(param) };
  }

  if (section === "issues") return param === undefined ? { page: "issues" } : { page: "issue", issue: decodeSegment(param) };
  if (section === "chats") return param === undefined ? { page: "chats" } : { page: "chats", id: decodeSegment(param) };
  if (section === "docs") return param === undefined ? { page: "docs" } : { page: "docs", docId: decodeSegment(param) };
  if (section === "runs" && param !== undefined) {
    return param === "compare" ? { page: "runCompare" } : { page: "run", id: decodeSegment(param) };
  }

  return unknown;
}
