// @vitest-environment node
import { MutationObserver, QueryClient } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import {
  applyRealtimeEvents,
  createApiClient,
  deliverableDownloadUrl,
  FrozenDeliverableSnapshotSchema,
  IssueDeliverableSchema,
  issueDeliverablesQueryOptions,
  ReviewListSchema,
  useCreateIssueDeliverableMutation,
  useCreateIssueDeliverableVersionMutation,
  useDeleteIssueDeliverableMutation,
  workKeys,
} from "../index";

const now = "2026-12-01T14:00:00Z";
const ws = "ws-deliv";

const wireVersion1 = {
  id: "ver-1",
  deliverable_id: "del-1",
  issue_id: "issue-1",
  version: 1,
  attachment_id: "att-1",
  doc_id: null,
  doc_revision: null,
  external_url: "",
  filename: "spec-v1.pdf",
  content_type: "application/pdf",
  size: 2048,
  change_note: "Initial specification",
  author_type: "member",
  author_id: "alice",
  created_at: now,
};

const wireDeliverable = {
  id: "del-1",
  workspace_id: ws,
  issue_id: "issue-1",
  slot_key: "prd-spec",
  title: "Product Spec",
  kind: "document",
  current_version: 1,
  current_attachment_id: "att-1",
  current_doc_id: null,
  current_doc_revision: null,
  current_url: "/api/attachments/att-1",
  current_filename: "spec-v1.pdf",
  current_content_type: "application/pdf",
  current_size: 2048,
  accepted_version: 1,
  accepted_review_id: "rev-1",
  accepted_at: now,
  created_by_type: "member",
  created_by_id: "alice",
  created_at: now,
  updated_at: now,
  versions: [wireVersion1],
};

let client: QueryClient;
vi.mock("@tanstack/react-query", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@tanstack/react-query")>()),
  useQueryClient: () => client,
  useMutation: (options: ConstructorParameters<typeof MutationObserver>[1]) => ({
    mutateAsync: new MutationObserver(client, options).mutate,
  }),
}));

beforeEach(() => {
  client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } });
});
afterEach(() => client.clear());

test("deliverable schemas, download URL helper, and frozen_deliverables on IssueReview map accurately", () => {
  const parsed = IssueDeliverableSchema.parse(wireDeliverable);
  expect(parsed.slotKey).toBe("prd-spec");
  expect(parsed.currentVersion).toBe(1);
  expect(parsed.acceptedVersion).toBe(1);
  expect(parsed.versions[0]?.filename).toBe("spec-v1.pdf");

  expect(deliverableDownloadUrl("https://baton.test/", "del/1")).toBe(
    "https://baton.test/api/deliverables/del%2F1/download",
  );
  expect(deliverableDownloadUrl("https://baton.test", "del-1", 2)).toBe(
    "https://baton.test/api/deliverables/del-1/download?version=2",
  );
  expect(deliverableDownloadUrl("", "del-1", 1)).toBe("/api/deliverables/del-1/download?version=1");

  const snap = FrozenDeliverableSnapshotSchema.parse({
    deliverable_id: "del-1",
    slot_key: "prd-spec",
    title: "Product Spec",
    kind: "document",
    version: 2,
    doc_id: "doc-1",
    doc_revision: 4,
  });
  expect(snap.deliverableId).toBe("del-1");
  expect(snap.version).toBe(2);
  expect(snap.docId).toBe("doc-1");
  expect(snap.docRevision).toBe(4);

  const reviewList = ReviewListSchema.parse({
    reviews: [
      {
        id: "rev-1",
        issue_id: "issue-1",
        workflow_id: "wf-1",
        round_no: 1,
        status_key: "review",
        state: "approved",
        reviewer_id: "alice",
        submitted_by_type: "agent",
        submitted_by_id: "agent-1",
        return_to_type: "none",
        return_to_id: "",
        step_criteria: "",
        issue_criteria: "",
        delivery: "Completed spec",
        source_comment_id: null,
        comment_revision: null,
        source_run_id: null,
        next_status_key: "done",
        back_status_key: "todo",
        decision_by: "alice",
        decision_reason: "Looks solid",
        frozen_deliverables: [
          {
            deliverable_id: "del-1",
            slot_key: "prd-spec",
            title: "Product Spec",
            kind: "document",
            version: 1,
          },
        ],
        submitted_at: now,
        decided_at: now,
        invalidated_at: null,
      },
    ],
  });
  expect(reviewList.reviews[0]?.frozenDeliverables).toHaveLength(1);
  expect(reviewList.reviews[0]?.frozenDeliverables[0]?.deliverableId).toBe("del-1");
  expect(reviewList.reviews[0]?.frozenDeliverables[0]?.version).toBe(1);
});

test("issue deliverables API endpoints, mutations, and realtime invalidation work end-to-end", async () => {
  const calls: Array<{ url: string; method: string; body: unknown }> = [];
  const fetch = vi.fn<typeof globalThis.fetch>(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    const body: unknown = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
    calls.push({ url, method, body });

    if (url.endsWith("/api/issues/issue-1/deliverables") && method === "GET") {
      return Response.json({ deliverables: [wireDeliverable] });
    }
    if (url.endsWith("/api/issues/issue-1/deliverables") && method === "POST") {
      return Response.json(wireDeliverable, { status: 201 });
    }
    if (url.endsWith("/api/issues/issue-1/deliverables/del-1/versions") && method === "POST") {
      return Response.json({
        ...wireDeliverable,
        current_version: 2,
        versions: [
          wireVersion1,
          { ...wireVersion1, id: "ver-2", version: 2, change_note: "Updated diagrams" },
        ],
      });
    }
    if (url.endsWith("/api/issues/issue-1/deliverables/del-1") && method === "DELETE") {
      return Response.json({ deleted: true });
    }
    return Response.json({ error: { code: "not_found", message: "Not found" } }, { status: 404 });
  });

  const api = createApiClient({
    baseUrl: "https://baton.test",
    fetch,
    getWorkspaceId: () => ws,
    getCsrfToken: () => "csrf",
  });

  const list = await client.fetchQuery(issueDeliverablesQueryOptions(api, ws, "issue-1"));
  expect(list.deliverables).toHaveLength(1);

  await useCreateIssueDeliverableMutation(api, ws).mutateAsync({
    issueId: "issue-1",
    input: {
      slotKey: "prd-spec",
      title: "Product Spec",
      kind: "document",
      attachmentId: "att-1",
      changeNote: "Initial specification",
    },
  });
  expect(calls.at(-1)?.body).toEqual({
    slot_key: "prd-spec",
    title: "Product Spec",
    kind: "document",
    attachment_id: "att-1",
    change_note: "Initial specification",
  });

  const bumped = await useCreateIssueDeliverableVersionMutation(api, ws).mutateAsync({
    issueId: "issue-1",
    deliverableId: "del-1",
    input: { attachmentId: "att-2", changeNote: "Updated diagrams" },
  });
  expect(bumped.currentVersion).toBe(2);
  expect(calls.at(-1)?.body).toEqual({
    attachment_id: "att-2",
    change_note: "Updated diagrams",
  });

  await useDeleteIssueDeliverableMutation(api, ws).mutateAsync({
    issueId: "issue-1",
    deliverableId: "del-1",
  });
  expect(calls.at(-1)?.method).toBe("DELETE");

  client.setQueryData(workKeys.issueDeliverables(ws, "issue-1"), list);
  applyRealtimeEvents(client, ws, [
    { type: "issue_deliverable:changed", workspace_id: ws, actor: null, payload: { issue_id: "issue-1" } },
  ]);
  expect(client.getQueryState(workKeys.issueDeliverables(ws, "issue-1"))?.isInvalidated).toBe(true);
});
