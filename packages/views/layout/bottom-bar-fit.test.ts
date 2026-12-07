import { expect, test } from "vitest";
import { fitTabs } from "./bottom-bar-fit";

test("tabs keep their full width while they all fit and nothing is decided before the bar is measured", () => {
  expect(fitTabs(undefined, 3)).toEqual({ capacity: undefined, width: 144 });
  expect(fitTabs(600, 3)).toEqual({ capacity: 3, width: 144 });
  expect(fitTabs(600, 0)).toEqual({ capacity: 0, width: 144 });
});

test("tabs shrink to share the space before any of them is moved into the overflow menu", () => {
  const fit = fitTabs(380, 3);
  expect(fit.capacity).toBe(3);
  expect(fit.width).toBeGreaterThanOrEqual(96);
  expect(fit.width).toBeLessThan(144);
  expect(3 * (fit.width + 4) - 4).toBeLessThanOrEqual(380);
});

test("what still does not fit goes into the overflow menu, which keeps its own room", () => {
  const fit = fitTabs(300, 5);
  expect(fit.capacity).toBe(2);
  expect(fit.width).toBeGreaterThanOrEqual(96);
  expect(fit.capacity! * (fit.width + 4) - 4 + 44).toBeLessThanOrEqual(300);
  expect(fitTabs(200, 3)).toEqual({ capacity: 1, width: 144 });
});

test("a bar too narrow for even one minimum tab shows only the overflow menu", () => {
  expect(fitTabs(100, 4)).toEqual({ capacity: 0, width: 96 });
});
