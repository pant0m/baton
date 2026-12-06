import { VerificationCheckResultSchema } from "@baton/core";
import { render, screen, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { t } from "../i18n";
import { RunVerificationResults } from "./run-context-receipt";

test("verification results mark done checks and leave baselines out of the summary", () => {
  const results = [
    { name: "unit", passed: false, exit_code: 1, attempt: 0, source: "issue", baseline: true },
    { name: "unit", passed: true, attempt: 1 },
    { name: "unit", passed: true, attempt: 1, source: "issue" },
  ].map(row => VerificationCheckResultSchema.parse(row));
  render(<RunVerificationResults results={results} />);
  const region = within(screen.getByRole("region", { name: t("runVerificationHeading") }));
  expect(region.getByText(t("runVerificationSummary", { passed: 2, total: 2 }))).toBeTruthy();
  const rows = region.getAllByRole("row").slice(1);
  expect(within(rows[0]!).getByText(t("runVerificationFromIssue"))).toBeTruthy();
  expect(within(rows[0]!).getByText(t("runVerificationBaseline"))).toBeTruthy();
  expect(within(rows[1]!).queryByText(t("runVerificationFromIssue"))).toBeNull();
  expect(within(rows[2]!).getByText(t("runVerificationFromIssue"))).toBeTruthy();
});
