import { expect, test } from "vitest";
import { planDrop, plannedPosition, type DropSlot } from "./drop-plan";

const cards = (ids: string[]) => ids.map(id => ({ id }));
const steps = [{ statusKey: "todo" }, { statusKey: "done" }];

test.each<[string, string, string[], DropSlot, string | null, string | null]>([
  ["same column up by one", "todo", ["a", "b", "m"], { kind: "card", id: "b", below: true }, "a", "b"],
  ["same column up by several", "todo", ["a", "b", "m"], { kind: "card", id: "a", below: true }, null, "a"],
  ["same column down by one", "todo", ["m", "a", "b"], { kind: "card", id: "a", below: false }, "a", "b"],
  ["same column down by several", "todo", ["m", "a", "b"], { kind: "card", id: "b", below: false }, "b", null],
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

test("refuses an unavailable workflow or illegal status, and allows other-status targets only when in the card's workflow", () => {
  const issue = { id: "m", statusKey: "todo" };
  const target = { statusKey: "done", cards: [] };
  expect(planDrop(issue, target, { kind: "top" }, null)).toBeNull();
  expect(planDrop(issue, target, { kind: "top" }, [{ statusKey: "todo" }])).toBeNull();
  expect(planDrop(issue, { ...target, other: true }, { kind: "top" }, null)).toBeNull();
  expect(planDrop(issue, { ...target, other: true }, { kind: "top" }, [{ statusKey: "todo" }])).toBeNull();
  expect(planDrop({ id: "m", statusKey: "legacy" }, { statusKey: "legacy", other: true, cards: cards(["m", "a"]) }, { kind: "card", id: "a" }, steps)).toBeNull();
  expect(planDrop(issue, { ...target, other: true }, { kind: "top" }, steps))
    .toEqual({ statusKey: "done", beforeId: null, afterId: null });
  expect(planDrop(issue, { statusKey: "todo", cards: cards(["m", "a"]) }, { kind: "top" }, null)).toBeNull();
});

test("dropping onto the dragged card itself sends no move", () => {
  expect(planDrop({ id: "m", statusKey: "todo" },
    { statusKey: "todo", cards: cards(["a", "m", "b"]) }, { kind: "card", id: "m", below: true }, steps)).toBeNull();
});

test("the reported position uses the same anchors as the drop and counts the moved card once", () => {
  const issue = { id: "m", statusKey: "todo" };
  const rows = cards(["a", "m", "b", "c"]);
  const input = planDrop(issue, { statusKey: "todo", cards: rows }, { kind: "card", id: "b" }, steps);
  expect(input).not.toBeNull();
  expect(plannedPosition(rows, issue.id, input!)).toEqual({ position: 3, count: 4 });
});
