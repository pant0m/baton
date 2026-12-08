// @vitest-environment node
import { QueryClient } from "@tanstack/react-query";
import * as fc from "fast-check";
import { describe, expect, it } from "vitest";
import {
  applyRealtimeEvents,
  CommentSchema,
  IssueDetailSchema,
  IssueSchema,
  ProjectSchema,
  RunContextExecutionSchema,
  RunContextResourceKindSchema,
  RunContextSquadModeSchema,
  RunContextWorkspaceStrategySchema,
  RunModeSchema,
  RunScopeSchema,
  RunStatusSchema,
  workKeys,
  type Issue,
  type RealtimeEvent,
} from "../index";

const ISO_TIME = "2026-11-27T01:00:00Z";
const WS_A = "a0a3d76d-4d83-4dda-84b0-f1cf453f0890";
const WS_B = "b5164fb8-468e-4199-92e4-c5abf49f8abe";
const ACTOR = { id: "member-1", type: "member" };

function baseIssueRaw(id = "issue-1", identifier = "BAT-1") {
  return {
    id,
    number: 1,
    identifier,
    title: "Sample issue",
    description: "Body",
    status_key: "todo",
    priority: "medium",
    assignee: null,
    creator: ACTOR,
    project_id: "proj-1",
    parent_id: null,
    start_date: null,
    due_date: null,
    position: 1000,
    revision: 2,
    created_at: ISO_TIME,
    updated_at: ISO_TIME,
    sub_issue_count: 0,
    sub_issue_done_count: 0,
    unread: true,
  };
}

describe("P11: Zod forward-compatibility and realtime cache sync invariants", () => {
  it("core response schemas tolerate unknown extra fields and unknown fallback enums from newer servers", () => {
    const extraFieldsArb = fc.dictionary(
      fc.stringMatching(/^future_[a-z0-9_]{1,12}$/),
      fc.oneof(fc.string(), fc.integer(), fc.boolean(), fc.constant(null)),
      { maxKeys: 6 },
    );
    const unknownEnumArb = fc.stringMatching(/^future_enum_[a-z0-9_]{1,12}$/);

    fc.assert(
      fc.property(extraFieldsArb, unknownEnumArb, (extras, futureEnum) => {
        const parsedIssue = IssueSchema.parse({
          ...baseIssueRaw(),
          ...extras,
          priority: futureEnum,
          active_run_status: futureEnum,
          pr_state: futureEnum,
          self_completed: futureEnum,
        });
        expect(parsedIssue.id).toBe("issue-1");
        expect(parsedIssue.identifier).toBe("BAT-1");
        expect(parsedIssue.activeRunStatus).toBeUndefined();
        expect(parsedIssue.prState).toBeUndefined();

        const parsedDetail = IssueDetailSchema.parse({
          ...baseIssueRaw(),
          attachments: [],
          ...extras,
        });
        expect(parsedDetail.id).toBe("issue-1");

        const parsedProject = ProjectSchema.parse({
          id: "proj-1",
          name: "Alpha",
          icon: "",
          description: "",
          status: futureEnum,
          priority: futureEnum,
          lead: null,
          start_date: null,
          target_date: null,
          workflow_id: "wf-1",
          creator: ACTOR,
          created_at: ISO_TIME,
          updated_at: ISO_TIME,
          progress: { done: 0, total: 0, cancelled: 0, percent: 0 },
          ...extras,
        });
        expect(parsedProject.id).toBe("proj-1");

        const parsedComment = CommentSchema.parse({
          id: "cmt-1",
          issue_id: "issue-1",
          root_id: null,
          reply_to_id: null,
          author: ACTOR,
          body: "hello",
          is_note: false,
          mentions: [],
          revision: 1,
          deleted: false,
          created_at: ISO_TIME,
          updated_at: ISO_TIME,
          attachments: [],
          ...extras,
        });
        expect(parsedComment.id).toBe("cmt-1");

        // Run enum fallbacks never throw on unknown future server values.
        expect(RunStatusSchema.parse(futureEnum)).toBe("unknown");
        expect(RunScopeSchema.parse(futureEnum)).toBe("unknown");
        expect(RunModeSchema.parse(futureEnum)).toBe("unknown");
        expect(RunContextWorkspaceStrategySchema.parse(futureEnum)).toBe("unknown");
        expect(RunContextResourceKindSchema.parse(futureEnum)).toBe("unknown");
        expect(RunContextSquadModeSchema.parse(futureEnum)).toBe("unknown");
        expect(RunContextExecutionSchema.parse({ run_mode: futureEnum, ...extras }).runMode).toBe("unknown");
      }),
      { numRuns: 100 },
    );
  });

  it("applyRealtimeEvents enforces workspace isolation, preserves runUsage on run_event:created, and patches issue_read in-place", () => {
    type Model = {
      wsAIssueListInvalidated: boolean;
      wsARunUsageInvalidated: boolean;
      wsAIssueUnread: boolean;
      wsBIssueListInvalidated: boolean;
      wsBProjectListInvalidated: boolean;
    };
    type Real = { client: QueryClient };

    const makeEvent = (type: string, payload: Record<string, unknown>, workspace_id: string): RealtimeEvent => ({
      type,
      payload,
      workspace_id,
      actor: null,
    });

    class OtherWorkspaceEventCmd implements fc.Command<Model, Real> {
      constructor(
        readonly type: string,
        readonly payload: Record<string, unknown>,
      ) {}
      check = () => true;
      run(_m: Model, r: Real) {
        applyRealtimeEvents(r.client, WS_A, [makeEvent(this.type, this.payload, WS_B)]);
        // Events from WS_B must never invalidate WS_A or WS_B queries while WS_A is active.
        expect(r.client.getQueryState(workKeys.issues(WS_B, {}))?.isInvalidated).toBe(false);
        expect(r.client.getQueryState(workKeys.projects(WS_B))?.isInvalidated).toBe(false);
      }
      toString = () => `OtherWs(${this.type})`;
    }

    class RunEventCreatedCmd implements fc.Command<Model, Real> {
      constructor(readonly runId: string) {}
      check = () => true;
      run(m: Model, r: Real) {
        applyRealtimeEvents(r.client, WS_A, [makeEvent("run_event:created", { run_id: this.runId }, WS_A)]);
        // Wave 2 invariant: high-frequency run_event:created must never invalidate runUsage.
        expect(r.client.getQueryState(workKeys.runUsage(WS_A, "run-1"))?.isInvalidated).toBe(m.wsARunUsageInvalidated);
        expect(r.client.getQueryState(workKeys.issues(WS_A, {}))?.isInvalidated).toBe(m.wsAIssueListInvalidated);
      }
      toString = () => `RunEventCreated(${this.runId})`;
    }

    class IssueReadChangedCmd implements fc.Command<Model, Real> {
      check = () => true;
      run(m: Model, r: Real) {
        applyRealtimeEvents(r.client, WS_A, [makeEvent("issue_read:changed", { issue_id: "issue-1" }, WS_A)]);
        m.wsAIssueUnread = false;
        const cached = r.client.getQueryData<Issue>(workKeys.issue(WS_A, "issue-1"));
        expect(cached?.unread).toBe(false);
        const cachedList = r.client.getQueryData<{ pages: { issues: Issue[] }[] }>(workKeys.issues(WS_A, {}));
        expect(cachedList?.pages[0]?.issues[0]?.unread).toBe(false);
        // Unfiltered issue list must NOT be invalidated by a targeted issue_read:changed event.
        expect(r.client.getQueryState(workKeys.issues(WS_A, {}))?.isInvalidated).toBe(m.wsAIssueListInvalidated);
      }
      toString = () => "IssueReadChanged(issue-1)";
    }

    class IssueUpdatedCmd implements fc.Command<Model, Real> {
      check = () => true;
      run(m: Model, r: Real) {
        applyRealtimeEvents(r.client, WS_A, [makeEvent("issue:updated", { id: "issue-1", identifier: "BAT-1" }, WS_A)]);
        m.wsAIssueListInvalidated = true;
        expect(r.client.getQueryState(workKeys.issues(WS_A, {}))?.isInvalidated).toBe(true);
        // Must still never touch WS_B.
        expect(r.client.getQueryState(workKeys.issues(WS_B, {}))?.isInvalidated).toBe(m.wsBIssueListInvalidated);
      }
      toString = () => "IssueUpdated(issue-1)";
    }

    class UnknownEventCmd implements fc.Command<Model, Real> {
      constructor(
        readonly type: string,
        readonly payload: Record<string, unknown>,
      ) {}
      check = () => true;
      run(m: Model, r: Real) {
        applyRealtimeEvents(r.client, WS_A, [makeEvent(this.type, this.payload, WS_A)]);
        expect(r.client.getQueryState(workKeys.runUsage(WS_A, "run-1"))?.isInvalidated).toBe(m.wsARunUsageInvalidated);
        expect(r.client.getQueryState(workKeys.issues(WS_B, {}))?.isInvalidated).toBe(m.wsBIssueListInvalidated);
      }
      toString = () => `Unknown(${this.type})`;
    }

    const commandArb = fc.commands(
      [
        fc.constantFrom("issue:created", "issue:updated", "issue:deleted", "project:deleted", "run:changed", "member:changed")
          .map((type) => new OtherWorkspaceEventCmd(type, { id: "issue-1", run_id: "run-1" })),
        fc.constantFrom("run-1", "run-2").map((id) => new RunEventCreatedCmd(id)),
        fc.constant(new IssueReadChangedCmd()),
        fc.constant(new IssueUpdatedCmd()),
        fc.stringMatching(/^future:[a-z_]{1,10}$/).map((type) => new UnknownEventCmd(type, { arbitrary: 123 })),
      ],
      { maxCommands: 15 },
    );

    fc.assert(
      fc.property(commandArb, (cmds) => {
        const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } });
        const parsedIssue = IssueSchema.parse(baseIssueRaw("issue-1", "BAT-1"));
        client.setQueryData(workKeys.issue(WS_A, "issue-1"), parsedIssue);
        client.setQueryData(workKeys.issues(WS_A, {}), { pages: [{ issues: [parsedIssue], nextCursor: null }], pageParams: [undefined] });
        client.setQueryData(workKeys.runUsage(WS_A, "run-1"), { usage: [] });
        client.setQueryData(workKeys.issues(WS_B, {}), { pages: [{ issues: [], nextCursor: null }], pageParams: [undefined] });
        client.setQueryData(workKeys.projects(WS_B), { projects: [] });

        const model: Model = {
          wsAIssueListInvalidated: false,
          wsARunUsageInvalidated: false,
          wsAIssueUnread: true,
          wsBIssueListInvalidated: false,
          wsBProjectListInvalidated: false,
        };
        fc.modelRun(() => ({ model, real: { client } }), cmds);
        client.clear();
      }),
      { numRuns: 100 },
    );
  });
});
