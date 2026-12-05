import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, onTestFinished, test, vi } from "vitest";
import { t } from "../i18n";
import { IssueDeliverablesSection } from "./issue-deliverables-section";
import { IssuePage } from "./issue-page";
import { issue, mountIssues, project } from "./issue-test-support";

const timestamp = "2026-12-01T15:00:00Z";
const issueRecord = issue(88, "review", { project_id: project.id });

test("renders sign-off freeze badges (exact frozen & post-acceptance amber re-review), version history dialog with ?version=K links & permalink copy, and adds deliverables across doc/url/upload sources", async () => {
  let loadState!: () => void;
  const ready = new Promise<void>(resolve => { loadState = resolve; });
  vi.stubGlobal("batonDesktop", {
    getState: async () => { await ready; return { serverUrl: "https://public.test/", daemon: { status: "stopped" } }; },
    subscribe: () => () => {},
  });
  onTestFinished(() => { vi.unstubAllGlobals(); });
  const writeText = vi.fn<(text: string) => Promise<void>>().mockResolvedValue(undefined);
  Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });

  const docs = [
    {
      id: "doc-prd",
      workspace_id: "one",
      project_id: project.id,
      parent_id: null,
      title: "PRD Specification",
      icon: "",
      position: 0,
      revision: 7,
      created_by_type: "member",
      created_by_id: "alice",
      updated_by_type: "member",
      updated_by_id: "alice",
      archived_at: null,
      created_at: timestamp,
      updated_at: timestamp,
    },
  ];

  let deliverables: Array<{
    id: string;
    workspace_id: string;
    issue_id: string;
    slot_key: string;
    title: string;
    kind: string;
    current_version: number;
    current_attachment_id: string | null;
    current_doc_id: string | null;
    current_doc_revision: number | null;
    current_url: string;
    current_filename: string;
    current_content_type: string;
    current_size: number;
    accepted_version: number | null;
    accepted_review_id: string | null;
    accepted_at: string | null;
    created_by_type: string;
    created_by_id: string;
    created_at: string;
    updated_at: string;
    versions: Array<Record<string, unknown>>;
  }> = [
    {
      id: "del-frozen",
      workspace_id: "one",
      issue_id: issueRecord.id,
      slot_key: "prd",
      title: "Approved PRD",
      kind: "document",
      current_version: 2,
      current_attachment_id: null,
      current_doc_id: "doc-prd",
      current_doc_revision: 7,
      current_url: "",
      current_filename: "",
      current_content_type: "text/markdown",
      current_size: 1024,
      accepted_version: 2,
      accepted_review_id: "rev-1",
      accepted_at: timestamp,
      created_by_type: "member",
      created_by_id: "alice",
      created_at: timestamp,
      updated_at: timestamp,
      versions: [
        {
          id: "ver-f1",
          deliverable_id: "del-frozen",
          issue_id: issueRecord.id,
          version: 1,
          attachment_id: null,
          doc_id: "doc-prd",
          doc_revision: 5,
          external_url: "",
          filename: "",
          content_type: "text/markdown",
          size: 900,
          change_note: "Draft PRD",
          author_type: "member",
          author_id: "alice",
          created_at: timestamp,
        },
        {
          id: "ver-f2",
          deliverable_id: "del-frozen",
          issue_id: issueRecord.id,
          version: 2,
          attachment_id: null,
          doc_id: "doc-prd",
          doc_revision: 7,
          external_url: "",
          filename: "",
          content_type: "text/markdown",
          size: 1024,
          change_note: "Finalized scope",
          author_type: "member",
          author_id: "alice",
          created_at: timestamp,
        },
      ],
    },
    {
      id: "del-updated",
      workspace_id: "one",
      issue_id: issueRecord.id,
      slot_key: "bench-report",
      title: "Benchmark Report",
      kind: "report",
      current_version: 3,
      current_attachment_id: "att-3",
      current_doc_id: null,
      current_doc_revision: null,
      current_url: "/api/attachments/att-3",
      current_filename: "bench-v3.pdf",
      current_content_type: "application/pdf",
      current_size: 4096,
      accepted_version: 1,
      accepted_review_id: "rev-1",
      accepted_at: timestamp,
      created_by_type: "member",
      created_by_id: "alice",
      created_at: timestamp,
      updated_at: timestamp,
      versions: [
        {
          id: "ver-u1",
          deliverable_id: "del-updated",
          issue_id: issueRecord.id,
          version: 1,
          attachment_id: "att-1",
          doc_id: null,
          doc_revision: null,
          external_url: "",
          filename: "bench-v1.pdf",
          content_type: "application/pdf",
          size: 2048,
          change_note: "Baseline run",
          author_type: "member",
          author_id: "alice",
          created_at: timestamp,
        },
        {
          id: "ver-u3",
          deliverable_id: "del-updated",
          issue_id: issueRecord.id,
          version: 3,
          attachment_id: "att-3",
          doc_id: null,
          doc_revision: null,
          external_url: "",
          filename: "bench-v3.pdf",
          content_type: "application/pdf",
          size: 4096,
          change_note: "Post-signoff rerun",
          author_type: "member",
          author_id: "alice",
          created_at: timestamp,
        },
      ],
    },
  ];

  const { writes } = mountIssues(
    <IssueDeliverablesSection
      issue={
        {
          id: issueRecord.id,
          identifier: issueRecord.identifier,
          title: issueRecord.title,
        } as never
      }
      apiBase="/bridge"
    />,
    {
      respond: (url, method, body) => {
        if (url.pathname === "/api/docs" && method === "GET") {
          return Response.json({ docs });
        }
        if (url.pathname === `/api/issues/${issueRecord.id}/deliverables` && method === "GET") {
          return Response.json({ deliverables });
        }
        if (url.pathname === `/api/issues/${issueRecord.id}/deliverables` && method === "POST") {
          const payload = body as { title: string; slot_key?: string; kind?: string; doc_id?: string; external_url?: string };
          const created = {
            ...deliverables[0]!,
            id: "del-new",
            slot_key: payload.slot_key ?? "",
            title: payload.title,
            kind: payload.kind ?? "document",
            current_version: 1,
            accepted_version: null,
            accepted_review_id: null,
            accepted_at: null,
            current_doc_id: payload.doc_id ?? null,
            current_doc_revision: payload.doc_id ? 7 : null,
            current_url: payload.external_url ?? "",
            versions: [],
          };
          deliverables = [...deliverables, created];
          return Response.json(created, { status: 201 });
        }
        if (url.pathname === `/api/issues/${issueRecord.id}/deliverables/del-frozen/versions` && method === "POST") {
          return Response.json({
            ...deliverables[0]!,
            current_version: 3,
          });
        }
        return undefined;
      },
    },
  );

  const section = within(await screen.findByRole("region", { name: t("deliverablesHeading") }));

  // Card 1: acceptedVersion === currentVersion (v2) -> green frozen badge
  expect(await section.findByText("Approved PRD")).toBeTruthy();
  expect(section.getByText("prd")).toBeTruthy();
  expect(section.getByText(t("deliverableAcceptedFrozen", { version: 2 }))).toBeTruthy();

  // Card 2: currentVersion (v3) > acceptedVersion (v1) -> BOTH accepted v1 AND amber v3 pending re-review
  expect(section.getByText("Benchmark Report")).toBeTruthy();
  expect(section.getByText(t("deliverableAcceptedBase", { version: 1 }))).toBeTruthy();
  expect(section.getByText(t("deliverablePendingReReview", { current: 3, accepted: 1 }))).toBeTruthy();

  // Download latest link points to /api/deliverables/{id}/download
  const downloadLatestLinks = section.getAllByRole("link", { name: t("deliverableDownloadLatest") });
  expect(downloadLatestLinks[0]?.getAttribute("href")).toBe(
    "/bridge/api/deliverables/del-frozen/download",
  );

  // Open version history dialog and verify byte-exact ?version=K links + Copy Permalink
  fireEvent.click(section.getAllByRole("button", { name: t("deliverableHistoryCount", { count: 2 }) })[0]!);
  const versionsDialog = within(
    await screen.findByRole("dialog", { name: t("deliverableVersionsDialogTitle", { title: "Approved PRD" }) }),
  );
  expect(versionsDialog.getByText("Finalized scope")).toBeTruthy();
  expect(versionsDialog.getByText("Draft PRD")).toBeTruthy();
  expect(versionsDialog.getByRole("link", { name: t("deliverableVersionDownload", { version: 2 }) }).getAttribute("href")).toBe(
    "/bridge/api/deliverables/del-frozen/download?version=2",
  );
  expect(versionsDialog.getByRole("link", { name: t("deliverableVersionDownload", { version: 1 }) }).getAttribute("href")).toBe(
    "/bridge/api/deliverables/del-frozen/download?version=1",
  );

  expect(versionsDialog.getAllByRole("button", { name: t("deliverableCopyPermalink") })[0]).toHaveProperty("disabled", true);
  loadState();
  await waitFor(() => expect(versionsDialog.getAllByRole("button", { name: t("deliverableCopyPermalink") })[0]).toHaveProperty("disabled", false));
  fireEvent.click(versionsDialog.getAllByRole("button", { name: t("deliverableCopyPermalink") })[0]!);
  expect(writeText).toHaveBeenCalledWith(
    "https://public.test/bridge/api/deliverables/del-frozen/download?version=2",
  );
  fireEvent.click(versionsDialog.getByRole("button", { name: t("close") }));

  // Add new deliverable linked to a Workspace Doc (snapshotting v7)
  fireEvent.click(section.getByRole("button", { name: t("deliverableAddAction") }));
  const createDialog = within(
    await screen.findByRole("dialog", { name: t("deliverableDialogCreateTitle") }),
  );
  fireEvent.click(createDialog.getByRole("button", { name: t("deliverableSourceDoc") }));
  fireEvent.change(createDialog.getByLabelText(t("deliverableDocPickerLabel")), {
    target: { value: "doc-prd" },
  });
  expect(createDialog.getByText(t("deliverableDocSnapshotHint", { revision: 7 }))).toBeTruthy();
  fireEvent.change(createDialog.getByLabelText(t("deliverableSlotKeyLabel")), {
    target: { value: "arch-doc" },
  });
  fireEvent.change(createDialog.getByLabelText(t("deliverableChangeNoteLabel")), {
    target: { value: "Linked workspace PRD v7" },
  });
  fireEvent.click(createDialog.getByRole("button", { name: t("deliverableSubmitCreate") }));

  await waitFor(() =>
    expect(writes.at(-1)).toEqual({
      path: `/api/issues/${issueRecord.id}/deliverables`,
      method: "POST",
      body: {
        title: "PRD Specification",
        slot_key: "arch-doc",
        kind: "document",
        doc_id: "doc-prd",
        change_note: "Linked workspace PRD v7",
      },
    }),
  );

  // Upload new version (v2 -> v3) via external URL on existing deliverable slot
  fireEvent.click(section.getAllByRole("button", { name: t("deliverableUploadNewVersion") })[0]!);
  const versionDialog = within(
    await screen.findByRole("dialog", {
      name: t("deliverableDialogVersionTitle", { title: "Approved PRD", from: 2, to: 3 }),
    }),
  );
  fireEvent.click(versionDialog.getByRole("button", { name: t("deliverableSourceUrl") }));
  fireEvent.change(versionDialog.getByLabelText(t("deliverableUrlLabel")), {
    target: { value: "https://example.test/prd-v3" },
  });
  fireEvent.change(versionDialog.getByLabelText(t("deliverableChangeNoteLabel")), {
    target: { value: "Published external v3 mirror" },
  });
  fireEvent.click(versionDialog.getByRole("button", { name: t("deliverableSubmitVersion", { version: 3 }) }));

  await waitFor(() =>
    expect(writes.at(-1)).toEqual({
      path: `/api/issues/${issueRecord.id}/deliverables/del-frozen/versions`,
      method: "POST",
      body: {
        external_url: "https://example.test/prd-v3",
        change_note: "Published external v3 mirror",
      },
    }),
  );
});

test("IssuePage renders IssueDeliverablesSection and IssueReviewPanel displays frozenDeliverables with ?version=K links", async () => {
  mountIssues(<IssuePage issue={issueRecord.identifier} apiBase="https://baton.test" />, {
    issues: [issueRecord],
    respond: (url, method) => {
      if (url.pathname === `/api/issues/${issueRecord.id}/reviews` && method === "GET") {
        return Response.json({
          reviews: [
            {
              id: "rev-round-1",
              issue_id: issueRecord.id,
              workflow_id: "custom",
              round_no: 1,
              status_key: "review",
              state: "approved",
              reviewer_id: "alice",
              submitted_by_type: "member",
              submitted_by_id: "alice",
              return_to_type: "none",
              return_to_id: "",
              step_criteria: "",
              issue_criteria: "",
              delivery: "Signed off deliverables",
              source_comment_id: null,
              comment_revision: null,
              source_run_id: null,
              next_status_key: "done",
              back_status_key: "todo",
              decision_by: "alice",
              decision_reason: "Verified exact v2 artifact",
              frozen_deliverables: [
                {
                  deliverable_id: "del-frozen",
                  slot_key: "prd",
                  title: "Approved PRD",
                  kind: "document",
                  version: 2,
                  doc_id: "doc-prd",
                  doc_revision: 7,
                },
              ],
              submitted_at: timestamp,
              decided_at: timestamp,
              invalidated_at: null,
            },
          ],
        });
      }
      if (url.pathname === `/api/issues/${issueRecord.id}/reviews/rev-round-1/diff` && method === "GET") {
        return Response.json({ review_id: "rev-round-1", run_id: null, diff: null, line_comments: [] });
      }
      if (url.pathname === `/api/issues/${issueRecord.id}/environments` && method === "GET") {
        return Response.json({ environments: [], specs: [] });
      }
      if (url.pathname === `/api/issues/${issueRecord.id}/usage`) {
        return Response.json({
          totals: {
            run_count: 0, retry_count: 0, input_tokens: 0, output_tokens: 0,
            cache_read_tokens: 0, cache_write_tokens: 0, total_tokens: 0, cost_usd: null, cost_missing_runs: 0,
          },
          by_agent: [],
        });
      }
      if (url.pathname === `/api/issues/${issueRecord.id}/runs`) {
        return Response.json({ runs: [], next_cursor: null });
      }
      if (url.pathname === `/api/issues/${issueRecord.id}/children`) {
        return Response.json({ issues: [] });
      }
      if (url.pathname === `/api/issues/${issueRecord.id}/comments`) {
        return Response.json({ comments: [] });
      }
      if (url.pathname === `/api/issues/${issueRecord.id}/activities`) {
        return Response.json({ activities: [] });
      }
      if (url.pathname === `/api/issues/${issueRecord.id}/summons`) {
        return Response.json({ summons: [] });
      }
      if (url.pathname === `/api/issues/${issueRecord.id}/dependencies`) {
        return Response.json({ waiting_on: [], blocking: [] });
      }
      if (url.pathname === `/api/issues/${issueRecord.id}/attachments`) {
        return Response.json({ attachments: [] });
      }
      if (url.pathname === `/api/issues/${issueRecord.id}/pull-requests`) {
        return Response.json({ pull_requests: [] });
      }
      if (url.pathname === "/api/workspace/code-settings") {
        return Response.json({ pr_sidebar_enabled: true });
      }
      if (url.pathname === "/api/quick-actions") {
        return Response.json({ quick_actions: [] });
      }
      if (url.pathname === "/api/pins") {
        return Response.json({ pins: [] });
      }
      if (url.pathname === "/api/agents/workload") {
        return Response.json({ agents: [] });
      }
      return undefined;
    },
  });

  fireEvent.click(await screen.findByRole("button", { name: t("deliverablesHeading") }));
  expect(await screen.findByRole("region", { name: t("deliverablesHeading") })).toBeTruthy();
  const reviewRegion = within(await screen.findByRole("region", { name: t("reviewTitle") }));
  fireEvent.click(reviewRegion.getByRole("button", { name: t("issueReviewHistory") }));
  expect(await reviewRegion.findByText(t("reviewFrozenDeliverables"))).toBeTruthy();
  const frozenDownload = reviewRegion.getByRole("link", {
    name: t("reviewFrozenDeliverableDownload", { version: 2 }),
  });
  expect(frozenDownload.getAttribute("href")).toBe(
    "https://baton.test/api/deliverables/del-frozen/download?version=2",
  );
});

test("DeliverableDialog uploads a local file via uploadAttachment and creates a deliverable", async () => {
  const { setup, me, workspace: testWs } = await import("../test-support");
  const { AuthGuard } = await import("../shared/auth-guard");
  const { WorkspaceGuard } = await import("../platform/workspace-guard");

  const uploadAttachment = vi.fn().mockResolvedValue({
    id: "att-uploaded-1",
    filename: "qa-summary.xlsx",
    contentType: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
    size: 512,
    url: "/api/attachments/att-uploaded-1",
    createdAt: timestamp,
  });
  const createIssueDeliverable = vi.fn().mockResolvedValue({
    id: "del-upload",
    workspaceId: testWs.id,
    issueId: issueRecord.id,
    slotKey: "qa-sheet",
    title: "qa-summary.xlsx",
    kind: "spreadsheet",
    currentVersion: 1,
    currentAttachmentId: "att-uploaded-1",
    currentDocId: null,
    currentDocRevision: null,
    currentUrl: "/api/attachments/att-uploaded-1",
    currentFilename: "qa-summary.xlsx",
    currentContentType: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
    currentSize: 512,
    acceptedVersion: null,
    acceptedReviewId: null,
    acceptedAt: null,
    createdByType: "member",
    createdById: "alice",
    createdAt: timestamp,
    updatedAt: timestamp,
    versions: [],
  });

  setup(
    <AuthGuard>
      <WorkspaceGuard slug={testWs.slug}>
        <IssueDeliverablesSection
          issue={{ id: issueRecord.id, identifier: issueRecord.identifier, title: issueRecord.title } as never}
        />
      </WorkspaceGuard>
    </AuthGuard>,
    {
      cachedMe: me,
      api: {
        listIssueDeliverables: vi.fn().mockResolvedValue({ deliverables: [] }),
        listDocs: vi.fn().mockResolvedValue({ docs: [] }),
        uploadAttachment,
        createIssueDeliverable,
      },
    },
  );

  const section = within(await screen.findByRole("region", { name: t("deliverablesHeading") }));
  expect(await section.findByText(t("deliverablesEmpty"))).toBeTruthy();

  fireEvent.click(section.getByRole("button", { name: t("deliverableAddAction") }));
  const dialog = within(await screen.findByRole("dialog", { name: t("deliverableDialogCreateTitle") }));

  const file = new File(["col1,col2\n1,2"], "qa-summary.xlsx", {
    type: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
  });
  fireEvent.change(dialog.getByLabelText(t("deliverableFilePickerLabel")), {
    target: { files: [file] },
  });
  fireEvent.change(dialog.getByLabelText(t("deliverableKindLabel")), {
    target: { value: "spreadsheet" },
  });
  fireEvent.change(dialog.getByLabelText(t("deliverableSlotKeyLabel")), {
    target: { value: "qa-sheet" },
  });
  fireEvent.click(dialog.getByRole("button", { name: t("deliverableSubmitCreate") }));

  await waitFor(() => expect(uploadAttachment).toHaveBeenCalledWith(file));
  await waitFor(() =>
    expect(createIssueDeliverable).toHaveBeenCalledWith(
      issueRecord.id,
      {
        title: "qa-summary.xlsx",
        slotKey: "qa-sheet",
        kind: "spreadsheet",
        attachmentId: "att-uploaded-1",
      },
      { workspaceId: testWs.id },
    ),
  );
});

test("a guest downloads deliverables but does not add, replace or delete them", async () => {
  const { setup, me, workspace: testWs } = await import("../test-support");
  const { AuthGuard } = await import("../shared/auth-guard");
  const { WorkspaceGuard } = await import("../platform/workspace-guard");
  const deliverable = {
    id: "del-report", workspaceId: testWs.id, issueId: issueRecord.id, slotKey: "report", title: "Final report", kind: "document",
    currentVersion: 1, currentAttachmentId: "att-1", currentDocId: null, currentDocRevision: null,
    currentUrl: "/api/attachments/att-1", currentFilename: "report.pdf", currentContentType: "application/pdf", currentSize: 512,
    acceptedVersion: null, acceptedReviewId: null, acceptedAt: null, createdByType: "member", createdById: "alice",
    createdAt: timestamp, updatedAt: timestamp, versions: [],
  };
  setup(
    <AuthGuard>
      <WorkspaceGuard slug={testWs.slug}>
        <IssueDeliverablesSection issue={{ id: issueRecord.id, identifier: issueRecord.identifier, title: issueRecord.title } as never} />
      </WorkspaceGuard>
    </AuthGuard>,
    {
      cachedMe: { ...me, workspaces: [{ ...testWs, role: "guest" }] },
      api: { listIssueDeliverables: vi.fn().mockResolvedValue({ deliverables: [deliverable] }) },
    },
  );

  const section = within(await screen.findByRole("region", { name: t("deliverablesHeading") }));
  expect(await section.findByRole("link", { name: t("deliverableDownloadLatest") })).toBeTruthy();
  expect(section.queryByRole("button", { name: t("deliverableAddAction") })).toBeNull();
  expect(section.queryByRole("button", { name: t("deliverableUploadNewVersion") })).toBeNull();
  expect(section.queryByRole("button", { name: t("deliverableDeleteAction") })).toBeNull();
});
