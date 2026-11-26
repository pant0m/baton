import { expect, test } from "vitest";
import { planDrop, type DropSlot } from "./drop-plan";

const cards = (ids: string[]) => ids.map(id => ({ id }));
const steps = [{ statusKey: "todo" }, { statusKey: "done" }];

test.each<[string, string, string[], DropSlot, string | null, string | null]>([
  ["same column up", "todo", ["a", "b", "m"], { kind: "card", id: "b" }, "a", "b"],
  ["same column down", "todo", ["m", "a", "b"], { kind: "card", id: "a" }, "a", "b"],
  ["same column in the upper half of a later card", "todo", ["m", "a", "b"], { kind: "card", id: "b", below: false }, "a", "b"],
  ["another column between cards", "done", ["a", "b"], { kind: "card", id: "b" }, "a", "b"],
  ["lower half of a cross-column card", "done", ["a", "b"], { kind: "card", id: "a", below: true }, "a", "b"],
  ["top", "done", ["a", "b"], { kind: "top" }, null, "a"],
  ["bottom", "done", ["a", "b"], { kind: "card", id: "b", below: true }, "b", null],
  ["empty", "done", [], { kind: "top" }, null, null],
  ["load more end", "done", ["a", "b"], { kind: "end" }, "b", null],
])("%s", (_, statusKey, ids, slot, beforeId, afterId) => {
  expect(planDrop({ id: "m", statusKey: "todo" }, { statusKey, cards: cards(ids) }, slot, steps))
    .toEqual({ statusKey, beforeId, afterId });
});

test("refuses an unavailable project workflow, an illegal status, and other-status targets", () => {
  const issue = { id: "m", statusKey: "todo" };
  const target = { statusKey: "done", cards: [] };
  expect(planDrop(issue, target, { kind: "top" }, null)).toBeNull();
  expect(planDrop(issue, target, { kind: "top" }, [{ statusKey: "todo" }])).toBeNull();
  expect(planDrop(issue, { ...target, other: true }, { kind: "top" }, steps)).toBeNull();
  expect(planDrop(issue, { statusKey: "todo", cards: cards(["m", "a"]) }, { kind: "top" }, null)).toBeNull();
});
