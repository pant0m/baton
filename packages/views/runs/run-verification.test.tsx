import { RunContextReceiptSchema, VerificationCheckResultSchema } from "@baton/core";
import { cleanup, render, screen, within } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { t } from "../i18n";
import { RunContextReceipt, RunVerificationResults } from "./run-context-receipt";

afterEach(() => vi.unstubAllGlobals());

test("narrow screens list each check as one stacked block instead of a table", () => {
  vi.stubGlobal("matchMedia", () => ({ matches: false, addEventListener: () => {}, removeEventListener: () => {} }));
  const results = [
    { name: "unit", passed: true, exit_code: 0, attempt: 0, source: "issue", baseline: true },
    { name: "unit", passed: true, exit_code: 0, attempt: 1, source: "issue" },
    { name: "lint", passed: false, exit_code: 1, attempt: 1, output_snippet: "bad style" },
  ].map(row => VerificationCheckResultSchema.parse(row));
  const { unmount } = render(<RunVerificationResults results={results} />);
  const region = within(screen.getByRole("region", { name: t("runVerificationHeading") }));
  expect(region.queryByRole("table")).toBeNull();
  expect(region.getByText(t("runVerificationSummary", { passed: 0, total: 1 }))).toBeTruthy();
  const items = region.getAllByRole("listitem");
  expect(items).toHaveLength(3);
  expect(within(items[0]!).getByText(t("runVerificationBaseline"))).toBeTruthy();
  expect(within(items[1]!).getByText(t("issueDoneCheckPassedAtBaseline"))).toBeTruthy();
  expect(within(items[2]!).getByText(t("runVerificationShowOutput"))).toBeTruthy();
  unmount();
});

test("verification results mark done checks, leave checks that passed before the work out of the count, and summarize by each check's latest attempt", () => {
  const results = [
    { name: "readme-exists", passed: true, exit_code: 0, attempt: 0, source: "issue", baseline: true },
    { name: "status-fixed", passed: false, exit_code: 2, attempt: 0, source: "issue", baseline: true },
    { name: "readme-exists", passed: true, exit_code: 0, attempt: 1, source: "issue" },
    { name: "status-fixed", passed: false, exit_code: 1, attempt: 1, source: "issue" },
    { name: "readme-exists", passed: true, exit_code: 0, attempt: 2, source: "issue" },
    { name: "status-fixed", passed: true, exit_code: 0, attempt: 2, source: "issue" },
  ].map(row => VerificationCheckResultSchema.parse(row));
  const { unmount } = render(<RunVerificationResults results={results} />);
  const region = within(screen.getByRole("region", { name: t("runVerificationHeading") }));
  const summaryBadge = region.getByText(t("runVerificationSummary", { passed: 1, total: 1 }));
  expect(summaryBadge.className).toContain("bg-success-surface");
  const rows = region.getAllByRole("row").slice(1);
  expect(rows).toHaveLength(6);
  expect(within(rows[0]!).getByText(t("runVerificationFromIssue"))).toBeTruthy();
  expect(within(rows[0]!).getByText(t("runVerificationBaseline"))).toBeTruthy();
  expect(within(rows[0]!).queryByText(t("issueDoneCheckPassedAtBaseline"))).toBeNull();
  expect(within(rows[2]!).getByText(t("issueDoneCheckPassedAtBaseline"))).toBeTruthy();
  expect(within(rows[3]!).queryByText(t("issueDoneCheckPassedAtBaseline"))).toBeNull();
  unmount();

  const failingLatest = [
    { name: "unit", passed: true, attempt: 1 },
    { name: "unit", passed: false, exit_code: 1, attempt: 2, source: "issue" },
  ].map(row => VerificationCheckResultSchema.parse(row));
  render(<RunVerificationResults results={failingLatest} />);
  const failingRegion = within(screen.getByRole("region", { name: t("runVerificationHeading") }));
  const failingBadge = failingRegion.getByText(t("runVerificationSummary", { passed: 1, total: 2 }));
  expect(failingBadge.className).toContain("bg-danger-surface");
});

test("a later run counts a done check that passed before the work as the header does, without baseline rows of its own", () => {
  // The server marks lint, which passed before the issue's first run; this run only holds its own attempts.
  const results = [
    { name: "unit", passed: true, attempt: 1, source: "issue" },
    { name: "lint", passed: true, attempt: 1, source: "issue", passed_at_baseline: true },
    { name: "build", passed: true, attempt: 1 },
  ].map(row => VerificationCheckResultSchema.parse(row));
  cleanup();
  render(<RunVerificationResults results={results} />);
  const region = within(screen.getByRole("region", { name: t("runVerificationHeading") }));
  expect(region.getByText(t("runVerificationSummary", { passed: 2, total: 2 }))).toBeTruthy();
  const rows = region.getAllByRole("row").slice(1);
  expect(within(rows[0]!).queryByText(t("issueDoneCheckPassedAtBaseline"))).toBeNull();
  expect(within(rows[1]!).getByText(t("issueDoneCheckPassedAtBaseline"))).toBeTruthy();
  expect(within(rows[2]!).queryByText(t("issueDoneCheckPassedAtBaseline"))).toBeNull();
});

test("context receipt renders the previous run's check failure with collapsed output tail", () => {
  const contextReceipt = RunContextReceiptSchema.parse({
    recorded_at: "2026-12-07T07:51:23Z",
    execution: { run_mode: "json", model: "gpt-5.3-codex", thinking_level: "", has_instructions: false, session_requested: true, custom_args_count: 0, env_var_keys: [] },
    issue: { identifier: "QEV-12", title: "Fix compile", status_key: "in_progress", priority: "medium" },
    project: null,
    workflow_step: null,
    squad: null,
    skills: [],
    mcp_servers: [],
    bundled_inputs_count: 0,
    inputs_truncated: false,
    daemon_ack: { received_at: "2026-12-07T07:51:23Z", workspace_strategy: "scratch", worktree_branch: "", staged_skill_count: 0, session_resumed: true },
    previous_failure: {
      run_id: "086977e1-e0d1-4a8b-bd31-621576122707",
      repeated: true,
      checks: [{ name: "compile-gate", passed: false, exit_code: 2, output_snippet: "main.go:12: undefined: MissingSymbol", source: "issue" }],
      changed_files: ["main.go", "go.mod"],
    },
  });
  render(<RunContextReceipt run={{ status: "completed", contextReceipt, verificationResults: [] }} />);
  const section = within(screen.getByRole("region", { name: t("runContextPreviousFailure") }));
  expect(section.getByText(t("runContextPreviousFailureRepeated"))).toBeTruthy();
  expect(section.getByText("compile-gate")).toBeTruthy();
  expect(section.getByText(t("runVerificationFromIssue"))).toBeTruthy();
  expect(section.getByText(t("runContextPreviousFailureExitCode", { code: "2" }))).toBeTruthy();
  expect(section.getByText("main.go")).toBeTruthy();
  expect(section.getByText("go.mod")).toBeTruthy();
  const outputText = section.getByText("main.go:12: undefined: MissingSymbol");
  const details = outputText.closest("details");
  expect(details).toBeTruthy();
  expect(details?.open).toBe(false);
});
