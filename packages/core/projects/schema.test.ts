// @vitest-environment node
import { expect, test } from "vitest";
import { ProjectActivityListSchema } from "../activities/schema";
import { InboxItemSchema } from "../inbox/schema";
import {
  projectBody,
  ProjectArchiveResultSchema,
  ProjectFolderListSchema,
  ProjectFolderSchema,
  ProjectListItemSchema,
  ProjectProgressTrendSchema,
  ProjectSchema,
  ProjectSubscriptionSchema,
} from "./schema";

const baseProject = {
  id: "proj-1",
  name: "Platform",
  icon: "",
  status: "in_progress",
  priority: "medium",
  lead: null,
  start_date: null,
  target_date: null,
  workflow_id: "wf-1",
  creator: { type: "member", id: "user-1" },
  created_at: "2026-06-01T10:00:00Z",
  updated_at: "2026-06-01T10:00:00Z",
  progress: { done: 1, total: 2, cancelled: 0, percent: 50 },
};

test("ProjectSchema defaults absent archived fields to null and parses populated values", () => {
  const legacy = ProjectSchema.parse({ ...baseProject, description: "" });
  expect(legacy.archivedAt).toBeNull();
  expect(legacy.archivedBy).toBeNull();

  const listItem = ProjectListItemSchema.parse({
    ...baseProject,
    archived_at: "2026-06-02T12:00:00Z",
    archived_by: "user-2",
  });
  expect(listItem.archivedAt).toBe("2026-06-02T12:00:00Z");
  expect(listItem.archivedBy).toBe("user-2");
});

test("ProjectArchiveResultSchema defaults missing paused_autopilot_ids to an empty array", () => {
  const withoutList = ProjectArchiveResultSchema.parse({ ...baseProject, description: "" });
  expect(withoutList.pausedAutopilotIds).toEqual([]);
  expect(withoutList.project.id).toBe("proj-1");

  const withList = ProjectArchiveResultSchema.parse({
    ...baseProject,
    description: "Desc",
    archived_at: "2026-06-02T12:00:00Z",
    archived_by: "user-1",
    paused_autopilot_ids: ["ap-1", "ap-2"],
  });
  expect(withList.pausedAutopilotIds).toEqual(["ap-1", "ap-2"]);
  expect(withList.project.archivedAt).toBe("2026-06-02T12:00:00Z");
});

test("ProjectSubscriptionSchema defaults missing fields safely", () => {
  expect(ProjectSubscriptionSchema.parse({})).toEqual({ subscribed: false, subscriberCount: 0 });
  expect(ProjectSubscriptionSchema.parse({ subscribed: true, subscriber_count: 3 })).toEqual({
    subscribed: true,
    subscriberCount: 3,
  });
});

test("ProjectActivityListSchema parses project-level archive/restore rows with null issue_id and unknown fallback", () => {
  const parsed = ProjectActivityListSchema.parse({
    activities: [
      {
        id: "63a17227-fce8-456a-84c3-e97cecc7e1b6",
        issue_id: null,
        issue_identifier: "",
        issue_title: "",
        actor: { type: "member", id: "user-1" },
        action: "project_archived",
        details: { paused_autopilot_ids: ["ap-1"] },
        created_at: "2026-06-02T12:00:00Z",
      },
      {
        id: "63a17227-fce8-456a-84c3-e97cecc7e1b7",
        issue_id: null,
        actor: { type: "member", id: "user-1" },
        action: "project_restored",
        details: {},
        created_at: "2026-06-02T13:00:00Z",
      },
      {
        id: "63a17227-fce8-456a-84c3-e97cecc7e1b8",
        issue_id: null,
        actor: { type: "member", id: "user-1" },
        action: "future_project_event",
        details: { extra: 1 },
        created_at: "2026-06-02T14:00:00Z",
      },
    ],
  });
  expect(parsed.activities[0]).toMatchObject({
    issueId: null,
    action: "project_archived",
    details: { paused_autopilot_ids: ["ap-1"] },
  });
  expect(parsed.activities[1]).toMatchObject({
    issueId: null,
    action: "project_restored",
    details: {},
  });
  expect(parsed.activities[2]).toMatchObject({
    issueId: null,
    action: "unknown",
  });
});

test("InboxItemSchema preserves project notification details", () => {
  const item = InboxItemSchema.parse({
    id: "inb-1",
    workspace_id: "ws-1",
    user_id: "user-1",
    issue_id: null,
    kind: "project_status_changed",
    title: "Platform",
    details: { project_id: "proj-1", project_name: "Platform", from: "planned", to: "in_progress" },
    created_at: "2026-06-02T12:00:00Z",
  });
  expect(item.issueId).toBeNull();
  expect(item.details).toEqual({
    project_id: "proj-1",
    project_name: "Platform",
    from: "planned",
    to: "in_progress",
  });
});

test("ProjectSchema defaults absent folder_id to null and parses populated folder_id", () => {
  const legacy = ProjectSchema.parse({ ...baseProject, description: "" });
  expect(legacy.folderId).toBeNull();

  const withFolder = ProjectListItemSchema.parse({ ...baseProject, folder_id: "folder-1" });
  expect(withFolder.folderId).toBe("folder-1");

  expect(projectBody({ folderId: "folder-1" })).toMatchObject({ folder_id: "folder-1" });
  expect(projectBody({ folderId: null })).toMatchObject({ folder_id: null });
});

test("ProjectProgressTrendSchema parses points and defaults missing fields safely", () => {
  expect(ProjectProgressTrendSchema.parse({})).toEqual({
    points: [],
    forecastCompletionDate: null,
    weeklyCompletionRate: null,
  });
  expect(ProjectProgressTrendSchema.parse({
    points: [{ week_start: "2026-06-01", scope: 8, completed: 3 }],
    forecast_completion_date: "2026-07-01",
    weekly_completion_rate: 2.5,
  })).toEqual({
    points: [{ weekStart: "2026-06-01", scope: 8, completed: 3 }],
    forecastCompletionDate: "2026-07-01",
    weeklyCompletionRate: 2.5,
  });
});

test("ProjectFolderSchema and ProjectFolderListSchema handle defaults", () => {
  expect(ProjectFolderListSchema.parse({ folders: null })).toEqual({ folders: [] });
  expect(ProjectFolderSchema.parse({
    id: "f-1",
    workspace_id: "ws-1",
    name: "Core",
    position: 2,
    created_by: "user-1",
    created_at: "2026-06-01T10:00:00Z",
    updated_at: "2026-06-01T10:00:00Z",
  })).toEqual({
    id: "f-1",
    workspaceId: "ws-1",
    name: "Core",
    position: 2,
    createdBy: "user-1",
    createdAt: "2026-06-01T10:00:00Z",
    updatedAt: "2026-06-01T10:00:00Z",
  });
});
