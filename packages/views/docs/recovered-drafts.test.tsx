import { act, fireEvent, screen, waitFor } from "@testing-library/react";
import { beforeAll, beforeEach, expect, test, vi } from "vitest";
import { formatDateTimeShort, t } from "../i18n";
import { issue, mountIssues } from "../issues/issue-test-support";
import { activeAgent, workspace } from "../test-support";
import { DocsPage } from "./docs-page";

let triggerClose: ((reason: "rejected" | "stale_epoch", content: string) => void) | undefined;
let publishPresence:
  | ((presence: {
      mode: "live" | "solo" | "reconnecting";
      visitors: Array<{ id: string; type: "member" | "agent"; name: string; avatar?: string }>;
    }) => void)
  | undefined;

vi.mock("./live-binding", () => ({
  connectEditor: (options: {
    session: { recordLiveClose: (reason: "rejected" | "stale_epoch", epoch: string, content: string) => void };
    grant: { epoch: string };
    publish: (presence: {
      mode: "live" | "solo" | "reconnecting";
      visitors: Array<{ id: string; type: "member" | "agent"; name: string; avatar?: string }>;
    }) => void;
    bound: (active: boolean) => void;
    ended: (reason: string) => void;
  }) => {
    options.bound(true);
    publishPresence = options.publish;
    options.publish({ mode: "live", visitors: [] });
    triggerClose = (reason, content) => {
      options.session.recordLiveClose(reason, options.grant.epoch, content);
      options.bound(false);
      options.ended(reason);
    };
    return { destroy: () => {}, drain: () => {} };
  },
}));

// The live-session assertions start after the lazy document editor has loaded.
beforeAll(async () => { await import("./document-workspace"); });
beforeEach(() => {
  triggerClose = undefined;
  publishPresence = undefined;
});

const timestamp = "2026-12-02T08:30:00Z";
const epoch = "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee";
const draftId = "11111111-2222-4333-8444-555555555555";

test.each(["rejected", "stale_epoch"] as const)(
  "closing a live session with %s retains local Markdown and epoch and offers server recovered drafts",
  async (reason) => {
    const copy = vi.fn(async () => {});
    Object.defineProperty(navigator, "clipboard", {
      configurable: true,
      value: { writeText: copy },
    });
    const docId = `doc-${reason}`;
    const docRow = {
      id: docId,
      workspace_id: workspace.id,
      project_id: null,
      parent_id: null,
      title: "Live recovery doc",
      icon: "doc",
      position: 0,
      revision: 1,
      created_by_type: "member",
      created_by_id: "alice",
      updated_by_type: "member",
      updated_by_id: "alice",
      archived_at: null,
      created_at: timestamp,
      updated_at: timestamp,
      content: "saved base",
      block_authors: [],
    };
    mountIssues(<DocsPage selectedDocId={docId} />, {
      issues: [issue(1)],
      respond: (url, method) => {
        if (url.pathname === "/api/docs") return Response.json({ docs: [docRow] });
        if (url.pathname === "/api/agents") return Response.json({ agents: [activeAgent] });
        if (url.pathname === "/api/squads") return Response.json({ squads: [] });
        if (url.pathname === `/api/docs/${docId}/comments`) return Response.json({ comments: [] });
        if (url.pathname === `/api/docs/${docId}/revisions`) return Response.json({ revisions: [] });
        if (url.pathname === `/api/docs/${docId}/collab-ticket` && method === "POST") {
          return Response.json({
            enabled: true,
            epoch,
            ticket: "eyJ0eXBlIjoibWVtYmVyIiwiaWQiOiJhbGljZSIsIm5hbWUiOiJBbGljZSJ9.sig",
            expires_at: Math.floor(Date.now() / 1000) + 300,
          });
        }
        if (url.pathname === `/api/docs/${docId}/recovered-drafts`) {
          return Response.json([{ id: draftId, epoch, updated_at: timestamp }]);
        }
        if (url.pathname === `/api/docs/${docId}/recovered-drafts/${draftId}`) {
          return new Response("# Server draft\n\nfrom journal", {
            status: 200,
            headers: { "Content-Type": "text/plain; charset=utf-8" },
          });
        }
        if (url.pathname === `/api/docs/${docId}`) return Response.json(docRow);
        return undefined;
      },
    });

    await waitFor(() => expect(triggerClose).toBeDefined());
    await screen.findByText(t("docLive"));

    act(() => {
      triggerClose!(reason, "local unsent markdown");
    });

    expect(await screen.findByText(t("docLiveClosedHeading"))).toBeTruthy();
    expect(screen.queryByText(new RegExp(epoch))).toBeNull();
    expect(screen.getAllByText("local unsent markdown").length).toBeGreaterThan(0);

    fireEvent.click(screen.getByRole("button", { name: t("docCopyLocalDraft") }));
    await waitFor(() => expect(copy).toHaveBeenCalledWith("local unsent markdown"));

    expect(await screen.findByText(formatDateTimeShort(timestamp))).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: t("docOpenRecoveredDraft") }));
    expect(await screen.findByText(/# Server draft/)).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: t("docCopyRecoveredDraft") }));
    await waitFor(() => expect(copy).toHaveBeenCalledWith("# Server draft\n\nfrom journal"));
  },
);

test("live header caps collaborator avatars at five with an overflow indicator", async () => {
  const docId = "doc-live-visitors";
  const docRow = {
    id: docId,
    workspace_id: workspace.id,
    project_id: null,
    parent_id: null,
    title: "Crowded Live Doc",
    icon: "doc",
    position: 0,
    revision: 1,
    created_by_type: "member",
    created_by_id: "alice",
    updated_by_type: "member",
    updated_by_id: "alice",
    archived_at: null,
    created_at: timestamp,
    updated_at: timestamp,
    content: "hello",
    block_authors: [],
  };

  mountIssues(<DocsPage selectedDocId={docId} />, {
    issues: [issue(1)],
    respond: (url, method) => {
      if (url.pathname === "/api/docs") return Response.json({ docs: [docRow] });
      if (url.pathname === "/api/doc-folders") return Response.json({ folders: [] });
      if (url.pathname === "/api/agents") return Response.json({ agents: [activeAgent] });
      if (url.pathname === `/api/docs/${docId}/comments`) return Response.json({ comments: [] });
      if (url.pathname === `/api/docs/${docId}/revisions`) return Response.json({ revisions: [] });
      if (url.pathname === `/api/docs/${docId}/collab-ticket` && method === "POST") {
        return Response.json({
          enabled: true,
          epoch,
          ticket: "eyJ0eXBlIjoibWVtYmVyIiwiaWQiOiJhbGljZSIsIm5hbWUiOiJBbGljZSJ9.sig",
          expires_at: Math.floor(Date.now() / 1000) + 300,
        });
      }
      if (url.pathname === `/api/docs/${docId}`) return Response.json(docRow);
      return undefined;
    },
  });

  await waitFor(() => expect(publishPresence).toBeDefined());
  await screen.findByText(t("docLive"));

  const visitors = Array.from({ length: 7 }, (_, i) => ({
    id: `user-${i + 1}`,
    type: "member" as const,
    name: `Reader ${i + 1}`,
  }));
  act(() => {
    publishPresence!({ mode: "live", visitors });
  });

  await waitFor(() => {
    expect(document.querySelectorAll("[data-visitor]")).toHaveLength(5);
    const overflow = document.querySelector("[data-visitors-more]");
    expect(overflow?.textContent).toBe("+2");
    expect(overflow?.getAttribute("title")).toBe("Reader 6, Reader 7");
  });
});
