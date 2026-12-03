import { expect, test } from "vitest";
import { validateWorkflowDraft } from "./editor-rules";

const required = ["todo", "done", "cancelled"].map(statusKey => ({ statusKey }));

test.each(["Delivery", "Default"])("workflow drafts named %s require the same steps and accept at most 50", (name) => {
  const optional = Array.from({ length: 48 }, (_, i) => ({ statusKey: `custom-${i}` }));
  expect(validateWorkflowDraft(" ", "", [...required.slice(0, 2), ...optional])).toEqual([
    { field: "name", reason: "name" }, { field: "steps", reason: "required" },
  ]);
  expect(validateWorkflowDraft(name, "", [...required, ...optional.slice(1)])).toEqual([]);
  expect(validateWorkflowDraft(name, "", [...required, ...optional])).toEqual([{ field: "steps", reason: "limit" }]);
});

test.each(["Delivery", "Default"])("workflow drafts named %s flag each invalid next or back target", (name) => {
  expect(validateWorkflowDraft(name, "", [
    ...required, { statusKey: "doing", nextStatusKey: "doing", backStatusKey: "missing" },
  ])).toEqual([
    { field: "next_status_key", reason: "target", statusKey: "doing" },
    { field: "back_status_key", reason: "target", statusKey: "doing" },
  ]);
});

test.each(["In\tvalid", "Name\t"])("workflow drafts reject control characters in names: %s", (name) => {
  expect(validateWorkflowDraft(name, "", required)).toEqual([{ field: "name", reason: "name_control" }]);
});
