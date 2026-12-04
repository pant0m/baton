// @vitest-environment node
import { expect, test } from "vitest";
import { parseErrorDetails } from "../api/errors";
import { createApiClient } from "../api/client";
import { IssueDetailSchema, IssueSchema } from "./schema";

const time = "2026-12-01T00:00:00Z";
const row = {
  id: "issue", number: 1, identifier: "ACM-1", title: "T", description: "", status_key: "todo", priority: "none",
  assignee: null, creator: { type: "member", id: "user" }, project_id: null, parent_id: null,
  start_date: null, due_date: null, position: 0, revision: 7, created_at: time, updated_at: time,
  sub_issue_count: 0, sub_issue_done_count: 0,
};

test("title and description revisions fall back to the combined revision of older servers", () => {
  expect(IssueSchema.parse(row)).toMatchObject({ revision: 7, titleRevision: 7, descriptionRevision: 7 });
  expect(IssueDetailSchema.parse({ ...row, title_revision: 2, description_revision: 5 }))
    .toMatchObject({ revision: 7, titleRevision: 2, descriptionRevision: 5 });
});

test("an issue collaboration grant is a workspace-scoped CSRF protected write", async () => {
  const api = createApiClient({
    baseUrl: "http://test",
    getCsrfToken: () => "csrf",
    fetch: async (url, init) => {
      expect(url).toBe("http://test/api/issues/issue/collab-ticket");
      expect(init?.method).toBe("POST");
      expect(new Headers(init?.headers).get("X-Workspace-ID")).toBe("workspace");
      expect(new Headers(init?.headers).get("X-CSRF-Token")).toBe("csrf");
      return Response.json({ enabled: true, ticket: "t.s", epoch: "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee", expires_at: 9 });
    },
  });
  await expect(api.issueCollabTicket("issue", { workspaceId: "workspace" }))
    .resolves.toEqual({ enabled: true, ticket: "t.s", epoch: "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee", expires_at: 9 });
});

test("text edits send their own revision and the legacy one only when given", async () => {
  const bodies: unknown[] = [];
  const api = createApiClient({
    baseUrl: "http://test",
    getCsrfToken: () => "csrf",
    fetch: async (_url, init) => {
      bodies.push(JSON.parse(String(init?.body)));
      return Response.json({ ...row, attachments: [] });
    },
  });
  await api.updateIssue("issue", { title: "A", titleRevision: 2 });
  await api.updateIssue("issue", { description: "B", descriptionRevision: 3, descriptionAttachmentIds: [] });
  await api.updateIssue("issue", { priority: "high", titleRevision: 4 });
  expect(bodies).toEqual([
    { title: "A", title_revision: 2 },
    { description: "B", description_revision: 3, description_attachment_ids: [] },
    { priority: "high" },
  ]);
});

test("a stale revision reports the split revisions when the server has them", () => {
  expect(parseErrorDetails("stale_revision", {
    code: "stale_revision", current: { title: "T", description: "D", revision: 9, title_revision: 4, description_revision: 6 },
  })).toMatchObject({ current: { revision: 9, title_revision: 4, description_revision: 6 } });
});
