import { SortableList } from "@baton/ui";
import { fireEvent, render, screen } from "@testing-library/react";
import { useLayoutEffect, useState } from "react";
import { expect, test, vi } from "vitest";
import "../test-support";
import { sortLabels } from "./settings-controls";

test("button moves restore focus after rendering and announce the new position", () => {
  const reordered = vi.fn();
  function List({ pending }: { pending: boolean }) {
    const [ids, setIds] = useState(["A", "B", "C", "D"]);
    return <SortableList items={ids.map(id => ({ id, label: id }))} labels={sortLabels}
      pending={pending} renderItem={item => item.label} onReorder={next => {
        reordered(next);
        // Simulate the focus loss a browser causes when React moves the row.
        (document.activeElement as HTMLElement).blur();
        setIds(next);
      }} />;
  }
  const { rerender } = render(<List pending={false} />);
  const down = screen.getByRole("button", { name: sortLabels.down("B") });
  down.focus();
  fireEvent.click(down);
  expect(document.activeElement).toBe(down);
  expect(document.querySelector('[aria-live="polite"].sr-only')?.textContent)
    .toBe(sortLabels.position("B", 3, 4));

  fireEvent.click(down);
  const up = screen.getByRole("button", { name: sortLabels.up("B") });
  expect(document.activeElement).toBe(up);
  expect(document.querySelector('[aria-live="polite"].sr-only')?.textContent)
    .toBe(sortLabels.position("B", 4, 4));
  expect(down.getAttribute("aria-disabled")).toBe("true");
  expect(down.className).toContain("aria-disabled:cursor-not-allowed!");
  expect(down).toHaveProperty("disabled", false);
  down.focus();
  fireEvent.click(down);
  expect(document.activeElement).toBe(down);
  expect(reordered).toHaveBeenCalledTimes(2);

  rerender(<List pending />);
  expect(up.getAttribute("aria-disabled")).toBe("true");
  expect(up).toHaveProperty("disabled", false);
  up.focus();
  fireEvent.click(up);
  expect(document.activeElement).toBe(up);
  expect(reordered).toHaveBeenCalledTimes(2);
});

test.each([false, true])("rollback restores focus only if the user stayed on the move control (moved away: %s)", movedAway => {
  const original = ["A", "B", "C"];
  function List() {
    const [optimistic, setOptimistic] = useState<string[]>();
    const [rejected, setRejected] = useState(false);
    useLayoutEffect(() => {
      if (rejected && !movedAway) {
        // A keyed row reinserted during the rollback can lose focus in the browser.
        screen.getByRole("button", { name: sortLabels.down("B") }).blur();
      }
    }, [rejected]);
    const reject = () => {
      setOptimistic(undefined);
      setRejected(true);
    };
    return <>
      <button>Elsewhere</button>
      <button onClick={reject}>Reject</button>
      <SortableList items={(optimistic ?? original).map(id => ({ id, label: id }))} labels={sortLabels}
        pending={!!optimistic} renderItem={item => item.label} onReorder={setOptimistic} />
    </>;
  }

  render(<List />);
  const up = screen.getByRole("button", { name: sortLabels.up("B") });
  const elsewhere = screen.getByRole("button", { name: "Elsewhere" });
  up.focus();
  fireEvent.click(up);
  expect(document.activeElement).toBe(screen.getByRole("button", { name: sortLabels.down("B") }));
  if (movedAway) elsewhere.focus();
  fireEvent.click(screen.getByRole("button", { name: "Reject" }));
  expect(document.activeElement).toBe(movedAway ? elsewhere : up);
});
