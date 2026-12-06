import {
  IssueDateWindowSchema, createApiClient, createMemoryStorage, issueDateWindowMs, type StorageAdapter, type Workspace,
} from "@baton/core";
import { fireEvent, screen, within } from "@testing-library/react";
import type { ReactNode } from "react";
import { beforeAll, vi } from "vitest";
import { t, type MessageKey } from "../i18n";
import { AuthGuard } from "../shared/auth-guard";
import { WorkspaceGuard } from "../platform/workspace-guard";
import type { NavigationAdapter } from "../platform/navigation";
import { me, setup, workspace } from "../test-support";
import { IssueViewProvider } from "../shared/issue-view-provider";

beforeAll(() => {
  Object.defineProperties(HTMLDialogElement.prototype, {
    showModal: { configurable: true, value(this: HTMLDialogElement) { this.open = true; } },
    close: { configurable: true, value(this: HTMLDialogElement) { this.open = false; } },
  });
});

export async function toggleFilter(facet: MessageKey, option: string) {
  fireEvent.click(screen.getByRole("button", { name: new RegExp(`^${t("issueFilterButton")}(?: |$)`, "u") }));
  const menu = await screen.findByRole("dialog", { name: t("issueFilterButton") });
  fireEvent.change(within(menu).getByRole("searchbox"), { target: { value: option } });
  fireEvent.click(await within(menu).findByRole("button", { name: `${t(facet)} · ${option}` }));
  fireEvent.keyDown(menu, { key: "Escape" });
}

export function filterPill(facet: MessageKey, option: string) {
  return screen.queryByRole("button", { name: t("issueFilterPillRemove", { label: `${t(facet)}: ${option}` }) });
}

export async function switchLayout(labelKey: "issueBoardView" | "issueListView" | "issueTableView" | "issueSwimlaneView" | "issueGanttView") {
  fireEvent.click(screen.getByRole("button", { name: t("issueDisplayButton") }));
  const popover = await screen.findByRole("dialog", { name: t("issueDisplayButton") });
  fireEvent.click(within(popover).getByRole("button", { name: t(labelKey) }));
  fireEvent.keyDown(popover, { key: "Escape" });
}

export async function currentLayoutPressed(labelKey: "issueBoardView" | "issueListView" | "issueTableView" | "issueSwimlaneView" | "issueGanttView") {
  fireEvent.click(screen.getByRole("button", { name: t("issueDisplayButton") }));
  const popover = await screen.findByRole("dialog", { name: t("issueDisplayButton") });
  const pressed = within(popover).getByRole("button", { name: t(labelKey) }).getAttribute("aria-pressed");
  fireEvent.keyDown(popover, { key: "Escape" });
  return pressed;
}

const date = "2026-11-27T00:00:00Z";
const alice = { type: "member", id: "alice" };
export const project = {
  id: "atlas", name: "Atlas", icon: "", description: "", status: "in_progress", priority: "none",
  start_date: null, target_date: null, lead: null, creator: alice, workflow_id: "custom",
  created_at: date, updated_at: date, progress: { done: 0, total: 0, cancelled: 0, percent: 0 },
};
const statuses = [
  { key: "todo", name: "Todo", category: "unstarted" },
  { key: "review", name: "Review", category: "started" },
  { key: "done", name: "Done", category: "done" },
  { key: "cancelled", name: "Cancelled", category: "closed" },
].map((status, position) => ({ ...status, position, is_builtin: status.key !== "review", color: "#123456" }));

function workflow(id: string, keys: string[], handler?: string) {
  return {
    id, name: id, description: "", is_default: id === "default", created_by: null, created_at: date, updated_at: date,
    steps: keys.map((status_key, position) => ({
      status_key, position, handler: status_key === handler ? alice : { type: "none", id: null }, instructions: "",
      next_status_key: null, back_status_key: null, effective_next_status_key: null,
    })),
  };
}

export const labels = [
  { id: "bug", name: "Bug", color: "#ef4444", description: "", created_at: date, updated_at: date },
  { id: "ui", name: "UI", color: "#3b82f6", description: "", created_at: date, updated_at: date },
];
export const labelSummary = (id: string) => {
  const found = labels.find(label => label.id === id);
  return { id, name: found?.name ?? id, color: found?.color ?? "#71717a" };
};

export const builtinIssueTypes = [
  {
    id: "type-task", key: "task", name: "Task", color: "#64748b", icon: "task", description: "",
    default_assignee: null, workflow_id: null, acceptance_template: "", fields: [],
    is_builtin: true, position: 0, created_at: date, updated_at: date,
  },
  {
    id: "type-bug", key: "bug", name: "Defect", color: "#dc2626", icon: "bug", description: "",
    default_assignee: null, workflow_id: null, acceptance_template: "- Root cause identified\n- Regression test added",
    fields: [
      { key: "repro_env", name: "Environment", kind: "text", required: false, placeholder: "macOS / Chrome", options: [] },
      { key: "repro_steps", name: "Reproduction steps", kind: "textarea", required: false, placeholder: "1. Open...", options: [] },
    ],
    is_builtin: true, position: 1, created_at: date, updated_at: date,
  },
  {
    id: "type-research", key: "research", name: "Research", color: "#8b5cf6", icon: "search", description: "",
    default_assignee: null, workflow_id: null, acceptance_template: "- Questions answered with evidence",
    fields: [
      { key: "research_questions", name: "Research questions", kind: "textarea", required: false, placeholder: "Core questions", options: [] },
      { key: "target_scope", name: "Scope", kind: "text", required: false, placeholder: "Scope", options: [] },
    ],
    is_builtin: true, position: 2, created_at: date, updated_at: date,
  },
];

export function issue(number: number, status_key = "todo", fields: Partial<{
  project_id: string; parent_id: string | null; priority: string; title: string; assignee: typeof alice; creator: { type: string; id: string };
  sub_issue_count: number; sub_issue_done_count: number; labels: { id: string; name: string; color: string }[];
  created_at: string; updated_at: string; waiting_count: number; has_cancelled_blocker: boolean;
  issue_type_key: string; custom_fields: Record<string, string>; owner_id: string | null;
  start_date: string | null; due_date: string | null;
  duplicate_of_id: string | null; duplicate_of_identifier: string | null;
  unread: boolean; subscribed: boolean; subscriber_ids: string[]; self_completed: boolean;
  description: string; active_run_status: string; active_agent_name: string; pr_count: number; pr_state: string;
  property_values: Record<string, unknown>;
}> = {}) {
  return {
    id: `id-${number}`, number, identifier: `ACM-${number}`, title: `Task ${number}`, description: "",
    status_key, priority: "none", assignee: null, creator: alice, project_id: null, parent_id: null,
    start_date: null as string | null,
    due_date: null as string | null,
    position: number, revision: 1, created_at: date, updated_at: date, sub_issue_count: 0,
    sub_issue_done_count: 0, ...fields,
  };
}

export function membersWithoutHandler(url: URL) {
  if (url.pathname === "/api/members") return Response.json({
    members: [{ user_id: "bob", name: "Bob", email: "bob@example.test", role: "member" }],
  });
}

export function failure(code: string, status = 409) {
  return Response.json({ error: { code, message: code } }, { status });
}

export function mountIssues(children: ReactNode, options: {
  issues?: ReturnType<typeof issue>[];
  storage?: StorageAdapter;
  onboardingGuideStorage?: StorageAdapter;
  handoff?: string;
  defaultKeys?: string[];
  navigation?: Partial<NavigationAdapter>;
  respond?: (url: URL, method: string, body: unknown) => Response | Promise<Response> | undefined;
  role?: Workspace["role"];
} = {}) {
  const rows = options.issues ?? [];
  const backlog = rows.some(row => row.status_key === "backlog") ? ["backlog"] : [];
  const writes: { path: string; method: string; body: unknown }[] = [];
  const reads: URL[] = [];
  const fetch = vi.fn<typeof globalThis.fetch>(async (input, init) => {
    const url = new URL(String(input));
    const { pathname: path, searchParams: params } = url;
    const method = init?.method ?? "GET";
    const body: unknown = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
    if (method === "GET") reads.push(url);
    else if (!path.endsWith("/comments/preview") && !path.endsWith("/collab-ticket")) writes.push({ path, method, body });
    const override = options.respond?.(url, method, body);
    if (override) return override;
    if (path.endsWith("/comments/preview")) return Response.json({ recipients: [] });
    if (method !== "GET") return failure("unexpected", 500);
    if (path === "/api/statuses") return Response.json({ statuses: [
      ...backlog.map(key => ({ ...statuses[0], key, name: "Backlog" })),
      ...statuses,
    ] });
    if (path === "/api/workflows") return Response.json({
      workflows: [workflow("default", options.defaultKeys ?? [...backlog, "todo", "review", "done", "cancelled"]),
        workflow("custom", [...backlog, "todo", "done", "cancelled"], options.handoff)],
    });
    if (path === "/api/runtimes") return Response.json({ runtimes: [] });
    if (path === "/api/agents") return Response.json({ agents: [] });
    if (path === "/api/squads") return Response.json({ squads: [] });
    if (path === "/api/labels") return Response.json({ labels });
    if (path === "/api/issue-types") return Response.json({ issue_types: builtinIssueTypes });
    if (path === "/api/issue-properties") return Response.json({ issue_properties: [] });
    if (path === "/api/issue-views") return Response.json({ views: [] });
    if (path === "/api/projects") return Response.json({ projects: [project] });
    if (path === "/api/projects/atlas") return Response.json(project);
    if (path === "/api/pins") return Response.json({ pins: [] });
    if (path === "/api/docs") return Response.json({ docs: [] });
    if (path === "/api/members") return Response.json({
      members: [{ user_id: "alice", name: "Alice", email: "alice@example.test", role: "owner" }],
    });
    if (path === "/api/issues") {
      const withinWindow = (iso: string, windowParam: string | null) => {
        if (!windowParam) return true;
        const parsed = IssueDateWindowSchema.safeParse(windowParam);
        if (!parsed.success) return true;
        return Date.parse(iso) >= Date.now() - issueDateWindowMs(parsed.data);
      };
      const afterTimestamp = (iso: string, afterParam: string | null) => {
        if (!afterParam) return true;
        const threshold = Date.parse(afterParam);
        return Number.isNaN(threshold) || Date.parse(iso) >= threshold;
      };
      return Response.json({
        issues: rows.filter(row => (!params.has("status_key") || params.getAll("status_key").includes(row.status_key)) &&
          (!params.has("project_id") || params.get("project_id") === (row.project_id ?? "none")) &&
          (!params.has("assignee") || params.get("assignee") === (row.assignee ? `${row.assignee.type}:${row.assignee.id}` : "none")) &&
          (!params.has("priority") || params.get("priority") === row.priority) &&
          (!params.has("label_id") || (row.labels ?? []).some(label => label.id === params.get("label_id"))) &&
          (!params.has("type_key") || ((row as { issue_type_key?: string }).issue_type_key ?? "task") === params.get("type_key")) &&
          (!params.has("creator") || params.get("creator") === `${row.creator.type}:${row.creator.id}`) &&
          withinWindow(row.created_at, params.get("created_window")) &&
          withinWindow(row.updated_at, params.get("updated_window")) &&
          afterTimestamp(row.created_at, params.get("created_after")) &&
          afterTimestamp(row.updated_at, params.get("updated_after")) &&
          (!params.has("q") || row.title.includes(params.get("q") ?? ""))),
        next_cursor: null,
      });
    }
    if (path.startsWith("/api/issues/")) {
      if (path.endsWith("/deliverables")) return Response.json({ deliverables: [] });
      if (path.endsWith("/peer-asks")) return Response.json({ peer_asks: [] });
      if (path.endsWith("/wakeups")) return Response.json({ wakeups: [] });
      const row = rows.find(row => path.endsWith("/" + row.identifier) || path.endsWith("/" + row.id));
      return row ? Response.json(row) : failure("not_found", 404);
    }
    return failure("unexpected", 500);
  });
  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => workspace.id });
  return { writes, reads, ...setup(
    <IssueViewProvider storage={options.storage ?? createMemoryStorage()}>
      <AuthGuard><WorkspaceGuard slug={workspace.slug}>{children}</WorkspaceGuard></AuthGuard>
    </IssueViewProvider>, {
      api, cachedMe: options.role ? { ...me, workspaces: [{ ...workspace, role: options.role }] } : me,
      navigation: options.navigation, onboardingGuideStorage: options.onboardingGuideStorage,
    },
  ) };
}
