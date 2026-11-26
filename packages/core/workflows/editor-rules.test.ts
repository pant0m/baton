import { expect, test } from "vitest";
import { validateWorkflowDraft } from "./editor-rules";

const required = ["todo", "done", "cancelled"].map(statusKey => ({ statusKey }));

test("workflow drafts require a custom name, required steps, and at most 50 steps", () => {
  const optional = Array.from({ length: 48 }, (_, i) => ({ statusKey: `custom-${i}` }));
  expect(validateWorkflowDraft(" ", "", [...required.slice(0, 2), ...optional])).toEqual([
    { field: "name", reason: "name" }, { field: "steps", reason: "required" },
  ]);
  expect(validateWorkflowDraft("Delivery", "", [...required, ...optional.slice(1)])).toEqual([]);
  expect(validateWorkflowDraft("Delivery", "", [...required, ...optional])).toEqual([{ field: "steps", reason: "limit" }]);
  expect(validateWorkflowDraft("Default", "Description", [...required, ...optional], true)).toEqual([]);
});

test("workflow drafts flag each invalid next or back target on its step", () => {
  expect(validateWorkflowDraft("Delivery", "", [
    ...required, { statusKey: "doing", nextStatusKey: "doing", backStatusKey: "missing" },
  ])).toEqual([
    { field: "next_status_key", reason: "target", statusKey: "doing" },
    { field: "back_status_key", reason: "target", statusKey: "doing" },
  ]);
});

test.each([
  ["Default", "reserved_name"], ["dEfAuLt", "reserved_name"], ["In\tvalid", "name_control"], ["Name\t", "name_control"],
])("workflow drafts distinguish reserved names from control characters: %s", (name, reason) => {
  expect(validateWorkflowDraft(name, "", required)).toEqual([{ field: "name", reason }]);
});
