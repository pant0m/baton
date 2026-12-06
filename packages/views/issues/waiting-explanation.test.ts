import { describe, expect, test } from "vitest";
import type { IssueDependencies } from "@baton/core";
import { waitingExplanation } from "./waiting-explanation";

type Item = IssueDependencies["waitingOn"][number];
const item = (identifier: string, state: Item["state"]): Item => ({ id: identifier, identifier, title: identifier, statusKey: "todo", state });

describe("waitingExplanation", () => {
  test("counts ended prerequisites and keeps the open ones in order", () => {
    const result = waitingExplanation({ waitingOn: [item("A-1", "satisfied"), item("A-2", "waiting"), item("A-3", "cancelled")], startHeld: true }, false);
    expect(result).toMatchObject({ total: 3, done: 1 });
    expect(result.open.map(row => row.identifier)).toEqual(["A-2", "A-3"]);
  });

  test.each([
    [{ startHeld: true, cancelled: false, deferred: false }, "auto"],
    [{ startHeld: true, cancelled: true, deferred: false }, "cancelled"],
    [{ startHeld: false, cancelled: false, deferred: true }, "manual"],
    [{ startHeld: false, cancelled: true, deferred: true }, "manual"],
    [{ startHeld: false, cancelled: false, deferred: false }, "none"],
  ] as const)("start outcome for %o is %s", ({ startHeld, cancelled, deferred }, start) => {
    const waitingOn = [item("A-1", cancelled ? "cancelled" : "waiting")];
    expect(waitingExplanation({ waitingOn, startHeld }, deferred).start).toBe(start);
  });
});
