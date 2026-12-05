import { expect, test } from "vitest";
import { compareCells, filterTableRows, nextTableSort, sortTableRows } from "./table-rows";

const rows = (...values: string[]) => values.map((value, index) => ({ index, texts: [value, `row ${index}`] }));
const order = (sorted: readonly { texts: readonly string[] }[]) => sorted.map(row => row.texts[0]);

test("a header click sorts ascending, then descending, then restores the original order", () => {
  const ascending = nextTableSort(undefined, 2);
  expect(ascending).toEqual({ column: 2, direction: "ascending" });
  const descending = nextTableSort(ascending, 2);
  expect(descending).toEqual({ column: 2, direction: "descending" });
  expect(nextTableSort(descending, 2)).toBeUndefined();
  expect(nextTableSort(descending, 0)).toEqual({ column: 0, direction: "ascending" });
});

test("numbers compare by value and other text with numeric-aware collation", () => {
  expect(compareCells("9", "10")).toBeLessThan(0);
  expect(compareCells("-3", "2")).toBeLessThan(0);
  expect(compareCells("1.5", "1.25")).toBeGreaterThan(0);
  expect(compareCells("1,200", "950")).toBeGreaterThan(0);
  expect(compareCells("item 2", "item 10")).toBeLessThan(0);
  expect(compareCells(" b ", "a")).toBeGreaterThan(0);
});

test("sorting keeps blank cells last in both directions and leaves ties in order", () => {
  const values = rows("10", "", "9", "100", "9");
  expect(order(sortTableRows(values, { column: 0, direction: "ascending" }))).toEqual(["9", "9", "10", "100", ""]);
  expect(sortTableRows(values, { column: 0, direction: "ascending" }).map(row => row.index).slice(0, 2)).toEqual([2, 4]);
  expect(order(sortTableRows(values, { column: 0, direction: "descending" }))).toEqual(["100", "10", "9", "9", ""]);
  expect(sortTableRows(values, undefined)).toBe(values);
});

test("filtering matches any cell regardless of case", () => {
  const values = rows("Alpha", "beta", "Gamma");
  expect(order(filterTableRows(values, "  ALP "))).toEqual(["Alpha"]);
  expect(order(filterTableRows(values, "row 2"))).toEqual(["Gamma"]);
  expect(filterTableRows(values, " ")).toBe(values);
  expect(filterTableRows(values, "zeta")).toEqual([]);
});
