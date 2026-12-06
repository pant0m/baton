import { createApiClient, type Me, type StorageAdapter, type Workspace } from "@baton/core";
import type { ReactNode } from "react";
import { beforeAll, vi } from "vitest";
import { AuthGuard } from "../shared/auth-guard";
import type { NavigationAdapter } from "../platform/navigation";
import { WorkspaceGuard } from "../platform/workspace-guard";
import { me, setup, workspace } from "../test-support";

beforeAll(() => {
  Object.defineProperties(HTMLDialogElement.prototype, {
    showModal: { configurable: true, value(this: HTMLDialogElement) { this.open = true; } },
    close: { configurable: true, value(this: HTMLDialogElement) { this.open = false; } },
  });
});

export function status(key: string, name: string, category: string, position = 0, is_builtin = false) {
  return { key, name, category, position, is_builtin, color: "#1234AB" };
}

export const library = [
  status("review", "Review", "started", 2), status("doing", "Doing", "started", 1, true),
  status("todo", "Todo", "unstarted", 1, true), status("backlog", "Backlog", "unstarted", 0, true),
  status("blocked", "Blocked", "started", 3, true), status("done", "Done", "done", 0, true),
  status("cancelled", "Cancelled", "closed", 0, true),
];

export type WireStep = ReturnType<typeof step>;
export function step(status_key: string, position: number, handler = { type: "none", id: null as string | null }) {
  return { status_key, position, handler, instructions: "", next_status_key: null as string | null,
    back_status_key: null as string | null, effective_next_status_key: null };
}

export function workflow(steps: WireStep[], is_default = false) {
  return { id: "flow", name: is_default ? "Default" : "Delivery", description: "", is_default, created_by: null,
    created_at: "2026-11-27T00:00:00Z", updated_at: "2026-11-27T00:00:00Z", steps };
}

export function wireSteps(steps: WireStep[]) {
  return steps.map(({ status_key, handler, instructions, next_status_key, back_status_key }) =>
    ({ status_key, handler, instructions, next_status_key, back_status_key }));
}

export function failure(code: string, status = 409, extras = {}) {
  return Response.json({ error: { code, message: code, ...extras } }, { status });
}

export function mountSettings(
  children: ReactNode,
  respond: (path: string, method: string, body: unknown, search: URLSearchParams) => Response | Promise<Response>,
  role: Workspace["role"] = "owner",
  options?: { chatDraftStorage?: StorageAdapter; navigation?: Partial<NavigationAdapter> },
) {
  const writes: { path: string; method: string; body: unknown }[] = [];
  const fetch = vi.fn<typeof globalThis.fetch>(async (url, options) => {
    const requestUrl = new URL(String(url));
    const path = requestUrl.pathname;
    const method = options?.method ?? "GET";
    const body: unknown = typeof options?.body === "string" ? JSON.parse(options.body) : undefined;
    if (method !== "GET" && !path.endsWith("/comments/preview")) writes.push({ path, method, body });
    return respond(path, method, body, requestUrl.searchParams);
  });
  const api = createApiClient({ baseUrl: "https://baton.test", fetch, getWorkspaceId: () => workspace.id });
  const cachedMe: Me = { ...me, workspaces: [{ ...workspace, role }] };
  return { writes, fetch, ...setup(<AuthGuard><WorkspaceGuard slug={workspace.slug}>{children}</WorkspaceGuard></AuthGuard>,
    { api, cachedMe, chatDraftStorage: options?.chatDraftStorage, navigation: options?.navigation }) };
}
