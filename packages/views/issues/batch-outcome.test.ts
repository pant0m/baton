import { describe, expect, it } from "vitest";
import { t } from "../i18n";
import { formatBatchOutcome } from "./batch-action-toolbar";

const skipped = (identifier: string, code: string, field = "") =>
  ({ id: identifier, identifier, reason: "server wording", code, field });

describe("formatBatchOutcome", () => {
  it("states skip reasons in the interface language", () => {
    const banner = formatBatchOutcome("update", {
      updatedIds: ["a"], deletedIds: [],
      skipped: [
        skipped("QA-1", "validation", "due_date"),
        skipped("QA-2", "validation", "parent_id"),
        skipped("QA-3", "parent_cycle"),
        skipped("QA-4", "unheard_of"),
      ],
    });
    expect(banner.tone).toBe("warning");
    expect(banner.message).toContain(t("batchSkipItem", { identifier: "QA-1", reason: t("batchSkipDateOrder") }));
    expect(banner.message).toContain(t("batchSkipItem", { identifier: "QA-2", reason: t("batchSkipParentSelf") }));
    expect(banner.message).toContain(t("batchSkipItem", { identifier: "QA-3", reason: t("batchSkipParentCycle") }));
    expect(banner.message).toContain(t("batchSkipItem", { identifier: "QA-4", reason: t("batchSkipOther") }));
    expect(banner.message).not.toContain("server wording");
    expect(banner.message).not.toContain("#QA-1");
  });
});
