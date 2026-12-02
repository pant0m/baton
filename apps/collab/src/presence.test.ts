import { expect, test, vi } from "vitest";
import * as Y from "yjs";
import { Awareness } from "y-protocols/awareness";
import { showAgent } from "./presence";

test("concurrent agents have distinct presence entries with independent expiry", () => {
  vi.useFakeTimers();
  const doc = new Y.Doc(),
    awareness = new Awareness(doc);
  const ids = () =>
    [...awareness.getStates().values()]
      .map((s) => s.user?.id)
      .filter(Boolean)
      .sort();
  try {
    showAgent(awareness, {
      id: "first",
      name: "First",
      avatar: "a",
      type: "agent",
    });
    vi.advanceTimersByTime(1000);
    showAgent(awareness, {
      id: "second",
      name: "Second",
      avatar: "b",
      type: "agent",
    });
    expect(ids()).toEqual(["first", "second"]);
    vi.advanceTimersByTime(2000);
    expect(ids()).toEqual(["second"]);
    vi.advanceTimersByTime(1000);
    expect(ids()).toEqual([]);
  } finally {
    doc.destroy();
    vi.useRealTimers();
  }
});
