import { IssueDetailSchema } from "@baton/core";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { t } from "../i18n";
import { IssueDoneChecksSection } from "./issue-done-checks-section";
import type { IssueSave } from "./issue-property-field";
import { issue } from "./issue-test-support";

const checked = IssueDetailSchema.parse({ ...issue(5), done_checks: [
  { name: "unit", command: "make test", timeout_seconds: 120, set_at: "2026-12-01T00:00:00Z", passed_at_baseline: false,
    latest: { run_id: "run-1", passed: false, exit_code: 2 } },
  { name: "lint", command: "make lint", timeout_seconds: 60, set_at: "2026-12-01T00:00:00Z", passed_at_baseline: true,
    latest: { run_id: "run-1", passed: true, exit_code: 0 } },
  { name: "docs", command: "make docs", timeout_seconds: 120, set_at: "2026-12-01T00:00:00Z", passed_at_baseline: false },
] });

test("lists done checks with their latest result and the baseline note", () => {
  render(<IssueDoneChecksSection issue={checked} save={vi.fn()} editable={false} />);
  const section = within(screen.getByRole("region", { name: t("issueDoneChecks") }));
  const items = section.getAllByRole("listitem");
  expect(within(items[0]!).getByText("unit")).toBeTruthy();
  expect(within(items[0]!).getByText("make test")).toBeTruthy();
  expect(within(items[0]!).getByText(t("issueDoneCheckFailed", { code: 2 }))).toBeTruthy();
  expect(within(items[1]!).getByText(t("issueDoneCheckPassed"))).toBeTruthy();
  expect(within(items[1]!).getByText(t("issueDoneCheckPassedAtBaseline"))).toBeTruthy();
  expect(within(items[2]!).getByText(t("issueDoneCheckNotRun"))).toBeTruthy();
  expect(section.queryByRole("button", { name: t("issueDoneChecksEdit") })).toBeNull();
});

test("a member edits, adds and removes done checks", async () => {
  const save = vi.fn<IssueSave>().mockResolvedValue(undefined);
  render(<IssueDoneChecksSection issue={checked} save={save} editable />);
  fireEvent.click(screen.getByRole("button", { name: t("issueDoneChecksEdit") }));
  const form = within(screen.getByRole("group", { name: t("issueDoneChecks") }));
  expect(form.queryByRole("button", { name: t("issueDoneCheckAdd") })).toBeNull();
  fireEvent.click(form.getAllByRole("button", { name: t("issueDoneCheckRemove") })[2]!);
  fireEvent.change(form.getAllByLabelText(t("issueDoneCheckCommand"))[0]!, { target: { value: "make test-all" } });
  fireEvent.change(form.getAllByLabelText(t("issueDoneCheckTimeout"))[1]!, { target: { value: "" } });
  fireEvent.click(form.getByRole("button", { name: t("issueDoneCheckAdd") }));
  const save$ = form.getByRole("button", { name: t("save") });
  expect((save$ as HTMLButtonElement).disabled).toBe(true);
  fireEvent.change(form.getAllByLabelText(t("issueDoneCheckName"))[2]!, { target: { value: "e2e" } });
  fireEvent.change(form.getAllByLabelText(t("issueDoneCheckCommand"))[2]!, { target: { value: "pnpm e2e" } });
  fireEvent.click(save$);
  await waitFor(() => expect(save).toHaveBeenCalledWith({ doneChecks: [
    { name: "unit", command: "make test-all", timeoutSeconds: 120 },
    { name: "lint", command: "make lint" },
    { name: "e2e", command: "pnpm e2e", timeoutSeconds: 120 },
  ] }));
  await waitFor(() => expect(screen.queryByRole("group", { name: t("issueDoneChecks") })).toBeNull());
});

test("a failed save keeps the form open with the error", async () => {
  const save = vi.fn<IssueSave>().mockRejectedValue(new Error("at most 3 done checks"));
  render(<IssueDoneChecksSection issue={IssueDetailSchema.parse(issue(6))} save={save} editable />);
  fireEvent.click(screen.getByRole("button", { name: t("issueDoneChecksAdd") }));
  const form = within(screen.getByRole("group", { name: t("issueDoneChecks") }));
  fireEvent.change(form.getByLabelText(t("issueDoneCheckName")), { target: { value: "unit" } });
  fireEvent.change(form.getByLabelText(t("issueDoneCheckCommand")), { target: { value: "make test" } });
  fireEvent.click(form.getByRole("button", { name: t("save") }));
  expect(await form.findByRole("alert")).toBeTruthy();
  expect(screen.getByRole("group", { name: t("issueDoneChecks") })).toBeTruthy();
});
