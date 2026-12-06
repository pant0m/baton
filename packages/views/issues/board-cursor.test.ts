import { expect, test } from "vitest";
import { boardNeighbor } from "./board-cursor";

const grid = [["a1", "a2", "a3"], [], ["c1"], ["d1", "d2"]];

test.each([
  ["a2", 1, "c1"],
  ["a3", 1, "c1"],
  ["c1", 1, "d1"],
  ["d2", -1, "c1"],
  ["c1", -1, "a1"],
  ["a2", -1, undefined],
  ["d1", 1, undefined],
  ["missing", 1, undefined],
] as const)("from %s moving %i lands on %s, skipping empty columns and keeping the row when it can", (from, direction, expected) => {
  expect(boardNeighbor(grid, from, direction)).toBe(expected);
});

test("the row is kept when the next column is long enough", () => {
  expect(boardNeighbor([["a1", "a2"], ["b1", "b2", "b3"]], "a2", 1)).toBe("b2");
});
