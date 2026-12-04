import type { Member, ProjectListItem } from "@baton/core";
import { describe, expect, test } from "vitest";
import {
  filterProjects,
  groupProjects,
  isProjectOverdue,
  projectScopeCounts,
  sortProjects,
} from "./project-list-model";

const now = "2026-12-01T00:00:00Z";
const alice: Member = { userId: "alice", name: "Alice", email: "alice@example.test", avatar: "", role: "owner", createdAt: now };
const bob: Member = { userId: "bob", name: "Bob", email: "bob@example.test", avatar: "", role: "member", createdAt: now };

function makeProject(id: string, overrides: Partial<ProjectListItem> = {}): ProjectListItem {
  return {
    id,
    name: `Project ${id}`,
    icon: "",
    status: "in_progress",
    priority: "medium",
    lead: { type: "member", id: "alice" },
    startDate: "2026-11-01",
    targetDate: "2026-12-15",
    workflowId: "wf-1",
    visibility: "workspace",
    memberCount: 1,
    creator: { type: "member", id: "alice" },
    createdAt: now,
    updatedAt: now,
    progress: { done: 2, total: 4, cancelled: 0, percent: 50 },
    ...overrides,
  };
}

describe("project-list-model", () => {
  const p1 = makeProject("1", { name: "Atlas", status: "in_progress", priority: "urgent", targetDate: "2026-11-10", progress: { done: 1, total: 4, cancelled: 0, percent: 25 } });
  const p2 = makeProject("2", { name: "Beacon", status: "planned", priority: "low", lead: { type: "member", id: "bob" }, targetDate: "2026-12-20", progress: { done: 3, total: 4, cancelled: 0, percent: 75 } });
  const p3 = makeProject("3", { name: "Cobalt", status: "completed", priority: "high", lead: null, targetDate: "2026-11-01", progress: { done: 4, total: 4, cancelled: 0, percent: 100 } });
  const p4 = makeProject("4", { name: "Delta", status: "cancelled", priority: "none", lead: null, targetDate: null, progress: { done: 0, total: 2, cancelled: 2, percent: 0 } });
  const all = [p1, p2, p3, p4];

  test("computes lifecycle scope counts and filters by scope, priority, lead, and search", () => {
    expect(projectScopeCounts(all)).toEqual({ all: 4, active: 2, closed: 2 });
    expect(filterProjects(all, { scope: "active", search: "", status: "", priority: "", lead: "" }).map(p => p.id)).toEqual(["1", "2"]);
    expect(filterProjects(all, { scope: "closed", search: "", status: "", priority: "", lead: "" }).map(p => p.id)).toEqual(["3", "4"]);
    expect(filterProjects(all, { scope: "all", search: "", status: "", priority: "urgent", lead: "" }).map(p => p.id)).toEqual(["1"]);
    expect(filterProjects(all, { scope: "all", search: "", status: "", priority: "", lead: "none" }).map(p => p.id)).toEqual(["3", "4"]);
    expect(filterProjects(all, { scope: "all", search: "", status: "", priority: "", lead: "member:bob" }).map(p => p.id)).toEqual(["2"]);
    expect(filterProjects(all, { scope: "all", search: "beac", status: "", priority: "", lead: "" }).map(p => p.id)).toEqual(["2"]);
  });

  test("sorts by name, priority, progress, and targetDate while keeping API order for default", () => {
    expect(sortProjects([p2, p1], "default", "asc").map(p => p.id)).toEqual(["2", "1"]);
    expect(sortProjects(all, "name", "desc").map(p => p.id)).toEqual(["4", "3", "2", "1"]);
    expect(sortProjects(all, "priority", "asc").map(p => p.id)).toEqual(["1", "3", "2", "4"]);
    expect(sortProjects(all, "progress", "desc").map(p => p.id)).toEqual(["3", "2", "1", "4"]);
    expect(sortProjects(all, "targetDate", "asc").map(p => p.id)).toEqual(["3", "1", "2", "4"]);
  });

  test("groups by status, priority, and lead", () => {
    const byStatus = groupProjects(all, "status", [alice, bob]);
    expect(byStatus.map(g => g.id)).toEqual(["in_progress", "planned", "completed", "cancelled"]);
    const byPriority = groupProjects(all, "priority", [alice, bob]);
    expect(byPriority.map(g => g.id)).toEqual(["urgent", "high", "low", "none"]);
    const byLead = groupProjects(all, "lead", [alice, bob]);
    expect(byLead.map(g => g.id)).toEqual(["member:alice", "member:bob", "none"]);
  });

  test("marks only active projects past targetDate as overdue", () => {
    expect(isProjectOverdue(p1, "2026-12-01")).toBe(true);
    expect(isProjectOverdue(p2, "2026-12-01")).toBe(false);
    expect(isProjectOverdue(p3, "2026-12-01")).toBe(false);
    expect(isProjectOverdue(p4, "2026-12-01")).toBe(false);
  });
});
