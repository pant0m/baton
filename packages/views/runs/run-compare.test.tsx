import { paths } from "@baton/core";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { t } from "../i18n";
import { failure, mountSettings } from "../settings/settings-test-support";
import { activeAgent, workspace } from "../test-support";
import { RunComparePage } from "./run-compare-page";
import { RunDetailPage } from "./run-detail-page";
import { formatRunDuration, runTriggerLabel } from "./run-display";

const now = "2026-12-01T00:00:00Z";

function wireRun(id: string, overrides: Record<string, unknown> = {}) {
  return {
    id,
    workspace_id: workspace.id,
    issue_id: "issue-1",
    agent_id: activeAgent.id,
    runtime_id: "rt-1",
    trigger_kind: "assign",
    triggered_by_type: "member",
    triggered_by_id: "alice",
    status: "completed",
    attempt: 1,
    retry_of_run_id: null,
    route_index: 0,
    routed_from_run_id: null,
    route_reason: "",
    effective_model: "",
    failure_kind: "",
    failure_message: "",
    created_at: now,
    updated_at: now,
    started_at: now,
    claimed_at: now,
    finished_at: now,
    last_heartbeat_at: now,
    ...overrides,
  };
}

const comparePayload = {
  left: {
    run_id: "run-left",
    status: "failed",
    agent_id: activeAgent.id,
    runtime_id: "rt-1",
    cli_kind: "claude",
    model: "claude-opus-4",
    route_index: 0,
    route_reason: "",
    routed_from_run_id: null,
    duration_ms: 12_000,
    total_tokens: 4_500,
    cost_usd: 0.045,
    tool_call_count: 5,
    error_count: 2,
    verification_passed: 1,
    verification_total: 2,
    diff_additions: 30,
    diff_deletions: 10,
    diff_files: 3,
    final_text: "Failed due to rate limit on primary model.",
    evidence: "check_failed",
    tool_sequence: ["read_file", "grep", "bash"],
  },
  right: {
    run_id: "run-right",
    status: "completed",
    agent_id: activeAgent.id,
    runtime_id: "rt-2",
    cli_kind: "codex",
    model: "gpt-5-codex",
    route_index: 1,
    route_reason: "quota_exceeded",
    routed_from_run_id: "run-left",
    duration_ms: 9_500,
    total_tokens: 3_200,
    cost_usd: 0.025,
    tool_call_count: 6,
    error_count: 0,
    verification_passed: 2,
    verification_total: 2,
    diff_additions: 42,
    diff_deletions: 8,
    diff_files: 4,
    final_text: "Implemented fix and passed all verification checks.",
    evidence: "checked",
    evidence_checks: 2,
    tool_sequence: ["read_file", "edit_file", "bash", "test_runner"],
  },
  deltas: {
    duration_ms: -2_500,
    total_tokens: -1_300,
    cost_usd: -0.02,
    tool_call_count: 1,
  },
  tool_diff: [
    { op: "same", tool: "read_file" },
    { op: "removed", tool: "grep" },
    { op: "added", tool: "edit_file" },
    { op: "same", tool: "bash" },
    { op: "added", tool: "test_runner" },
  ],
};

test("RunComparePage renders KPI table, deltas, outputs, tool sequence diff toggle, and updates URL on selection", async () => {
  const recentRuns = [
    wireRun("run-left", { status: "failed" }),
    wireRun("run-right", { status: "completed", trigger_kind: "failover", route_index: 1 }),
  ];

  const { navigation } = mountSettings(
    <RunComparePage leftRunId="run-left" rightRunId="run-right" />,
    (path, _method, _body, search) => {
      if (path === "/api/runs") return Response.json({ runs: recentRuns, next_cursor: null });
      if (path === "/api/agents") return Response.json({ agents: [activeAgent] });
      if (path === "/api/runs/compare") {
        const left = search.get("left");
        const right = search.get("right");
        if (left === "run-left" && right === "run-right") {
          return Response.json(comparePayload);
        }
        if (left === "run-right" && right === "run-left") {
          return Response.json({
            ...comparePayload,
            left: comparePayload.right,
            right: comparePayload.left,
            deltas: { duration_ms: 2_500, total_tokens: 1_300, cost_usd: 0.02, tool_call_count: -1 },
          });
        }
      }
      return failure("not_found", 404);
    },
  );

  const table = await screen.findByRole("table", { name: t("runCompareTitle") });
  expect(t("runCompareRoutePrimary")).not.toContain("Hop");
  expect(t("runCompareRowVerification")).not.toContain("PreComplete");
  const rightSelect = screen.getByLabelText(t("runCompareRightLabel"));
  expect(within(rightSelect).getByRole("option", { name: new RegExp(t("runCompareRouteHopNoReason", { hop: 1 }), "u") })).toBeTruthy();
  expect(within(rightSelect).queryByRole("option", { name: /Hop 1/u })).toBeNull();
  expect(within(table).getByText("claude · claude-opus-4")).toBeTruthy();
  const evidenceRow = within(table).getByRole("row", { name: new RegExp(t("runCompareRowEvidence")) });
  expect(within(evidenceRow).getByText(t("runEvidenceCheckFailed")).className).toContain("whitespace-normal");
  expect(within(evidenceRow).getByText(t("runEvidenceChecked", { count: 2 })).className).toContain("whitespace-normal");
  expect(within(table).getByText("codex · gpt-5-codex")).toBeTruthy();
  expect(within(table).getByText(t("runCompareRoutePrimary"))).toBeTruthy();
  expect(within(table).getByText(t("runCompareRouteHop", { hop: 1, reason: "quota_exceeded" }))).toBeTruthy();
  expect(within(table).getByText(formatRunDuration(12_000))).toBeTruthy();
  expect(within(table).getByText(formatRunDuration(9_500))).toBeTruthy();
  expect(within(table).getByText(`-${formatRunDuration(2_500)}`)).toBeTruthy();
  expect(within(table).getByText("-1,300")).toBeTruthy();
  expect(within(table).getByText("-$0.0200")).toBeTruthy();
  expect(within(table).getByText("+1")).toBeTruthy();
  expect(within(table).getByText("-2")).toBeTruthy();
  expect(within(table).getByText("1/2")).toBeTruthy();
  expect(within(table).getByText("2/2")).toBeTruthy();
  expect(within(table).getByText(`+30 / -10 · ${t("runCompareDiffFiles", { count: 3 })}`)).toBeTruthy();
  expect(within(table).getByText(`+42 / -8 · ${t("runCompareDiffFiles", { count: 4 })}`)).toBeTruthy();

  // Side-by-side final outputs.
  expect(screen.getByText("Failed due to rate limit on primary model.")).toBeTruthy();
  expect(screen.getByText("Implemented fix and passed all verification checks.")).toBeTruthy();

  // Toggle to tool sequence diff view.
  fireEvent.click(screen.getByRole("button", { name: new RegExp(t("runCompareTabTools"), "u") }));
  const diffList = await screen.findByRole("list", { name: t("runCompareToolDiffTitle") });
  const rows = within(diffList).getAllByRole("listitem");
  expect(rows).toHaveLength(5);
  expect(rows.map(row => row.getAttribute("data-diff-op"))).toEqual(["same", "removed", "added", "same", "added"]);
  expect(within(diffList).getByText("grep")).toBeTruthy();
  expect(within(diffList).getByText("edit_file")).toBeTruthy();
  expect(within(diffList).getByText("test_runner")).toBeTruthy();
  expect(screen.getByText(t("runCompareToolDiffSummary", { same: 2, added: 2, removed: 1 }))).toBeTruthy();

  // Swapping updates URL via navigation.replace.
  fireEvent.click(screen.getByRole("button", { name: t("runCompareSwap") }));
  expect(navigation.replace).toHaveBeenCalledWith(paths.runCompare(workspace.slug, "run-right", "run-left"));
});

test("RunComparePage shows empty prompt when one side is missing and replaces URL when picks are made", async () => {
  const recentRuns = [wireRun("run-a"), wireRun("run-b")];
  const { navigation } = mountSettings(
    <RunComparePage leftRunId="run-a" />,
    (path) => {
      if (path === "/api/runs") return Response.json({ runs: recentRuns, next_cursor: null });
      if (path === "/api/agents") return Response.json({ agents: [activeAgent] });
      if (path === "/api/runs/compare") return Response.json(comparePayload);
      return failure("not_found", 404);
    },
  );

  expect(await screen.findByText(t("runCompareEmptyTitle"))).toBeTruthy();

  const rightSelect = screen.getByLabelText(t("runCompareRightLabel"));
  await within(rightSelect).findByRole("option", { name: /run-b/u });
  fireEvent.change(rightSelect, { target: { value: "run-b" } });
  expect(navigation.replace).toHaveBeenCalledWith(paths.runCompare(workspace.slug, "run-a", "run-b"));
  await waitFor(() => expect(screen.getByRole("table", { name: t("runCompareTitle") })).toBeTruthy());
});

test("RunDetailPage displays failover badge, effective model, failover compare link, and compact compare button", async () => {
  expect(runTriggerLabel("failover")).toBe(t("runTriggerFailover"));

  const failoverRun = wireRun("run-hop-1", {
    trigger_kind: "failover",
    route_index: 1,
    route_reason: "rate_limited",
    routed_from_run_id: "run-hop-0",
    effective_model: "gpt-5-codex",
  });

  mountSettings(<RunDetailPage slug={workspace.slug} id="run-hop-1" />, (path) => {
    if (path === "/api/runs/run-hop-1") return Response.json(failoverRun);
    if (path.endsWith("/events")) return Response.json({ events: [], has_more: false, next_after_seq: 0 });
    if (path.endsWith("/usage")) return Response.json({ usage: [] });
    if (path.endsWith("/inputs")) return Response.json({ inputs: [] });
    if (path === "/api/agents") return Response.json({ agents: [activeAgent] });
    if (path === "/api/runtimes") return Response.json({ runtimes: [] });
    return failure("not_found", 404);
  });

  expect(await screen.findByText(t("runFailoverBadge", { hop: 1, reason: "rate_limited" }))).toBeTruthy();
  expect(screen.getByText(t("runFailoverEffectiveModel", { model: "gpt-5-codex" }))).toBeTruthy();
  expect(screen.getByText(t("runTriggerFailover"))).toBeTruthy();

  const failoverCompareLink = screen.getByRole("link", { name: t("runCompareFailoverSource") });
  expect(failoverCompareLink.getAttribute("href")).toBe(paths.runCompare(workspace.slug, "run-hop-0", "run-hop-1"));

  const genericCompareLink = screen.getByRole("link", { name: t("runCompareAction") });
  expect(genericCompareLink.getAttribute("href")).toBe(paths.runCompare(workspace.slug, "run-hop-1"));
});

test("RunComparePage surfaces truncation notice when tool sequence is capped at 500", async () => {
  const truncatedPayload = {
    ...comparePayload,
    left: { ...comparePayload.left, tool_call_count: 510, tool_sequence_truncated: true },
  };
  mountSettings(
    <RunComparePage leftRunId="run-left" rightRunId="run-right" />,
    (path) => {
      if (path === "/api/runs") return Response.json({ runs: [wireRun("run-left"), wireRun("run-right")], next_cursor: null });
      if (path === "/api/agents") return Response.json({ agents: [activeAgent] });
      if (path === "/api/runs/compare") return Response.json(truncatedPayload);
      return failure("not_found", 404);
    },
  );
  await screen.findByRole("table", { name: t("runCompareTitle") });
  fireEvent.click(screen.getByRole("button", { name: t("runCompareTabTools") }));
  expect(await screen.findByText(t("runCompareToolDiffTruncated"))).toBeTruthy();
});
