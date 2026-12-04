import type { Workspace } from "@baton/core";
import type { ReactNode } from "react";
import { failure, library, mountSettings, step, workflow } from "../settings/settings-test-support";

export const projectsPath = "/api/projects";
export const projectPath = `${projectsPath}/project-1`;
export const resourcesPath = `${projectPath}/resources`;
export const previewPath = `${projectPath}/workflow-preview`;
export const switchPath = `${projectPath}/workflow`;
const timestamp = "2026-11-27T00:00:00Z";
export const project = {
  id: "project-1", name: "Atlas", icon: "A", description: "", status: "in_progress", priority: "medium",
  lead: { type: "member", id: "alice" }, creator: { type: "member", id: "alice" },
  start_date: null, target_date: "2026-12-01", workflow_id: "flow", folder_id: null,
  created_at: timestamp, updated_at: timestamp, progress: { done: 3, total: 8, cancelled: 2, percent: 38 },
};
export const repository = {
  id: "repo", project_id: project.id, label: "Source", position: 1, created_by: "alice",
  created_at: timestamp, updated_at: timestamp, kind: "repository",
  ref: { url: "https://example.test/atlas", git_ref: "main" },
};
export const branchWorkflow = { ...workflow([step("todo", 0), step("done", 1)], false), id: "branch", name: "Branch" };
export const defaultWorkflow = { ...workflow([step("todo", 0), step("done", 1)], true), id: "default" };

export function mountProject(children: ReactNode, respond?: (path: string, method: string, body: unknown) => Response | Promise<Response> | undefined,
  role: Workspace["role"] = "owner") {
  return mountSettings(children, (path, method, body) => {
    const result = respond?.(path, method, body);
    if (result) return result;
    if (method !== "GET") return failure("unexpected", 500);
    switch (path) {
      case projectsPath: return Response.json({ projects: [project] });
      case projectPath: return Response.json(project);
      case `${projectPath}/progress`: return Response.json({ points: [], forecast_completion_date: null, weekly_completion_rate: null });
      case "/api/project-folders": return Response.json({ folders: [] });
      case resourcesPath: return Response.json({ resources: [] });
      case "/api/members": return Response.json({ members: [
        { user_id: "alice", name: "Alice", email: "alice@example.test", role },
      ] });
      case "/api/workflows": return Response.json({ workflows: [branchWorkflow, defaultWorkflow, workflow([])] });
      case "/api/statuses": return Response.json({ statuses: library });
      default: return failure("unexpected", 500);
    }
  }, role);
}
