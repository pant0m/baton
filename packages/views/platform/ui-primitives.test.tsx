import {
  CloseIcon, ConfirmDialog, DataTable, Dialog, IconButton, IconPicker, PanelDialog, PropertyChip, TableBody, TableCell, TableHead,
  TableHeaderCell, TableRow, Tooltip,
} from "@baton/ui";
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { act } from "react";
import { afterEach, beforeAll, expect, test, vi } from "vitest";

// @baton/ui has no test runner of its own; its dialog, table and icon-button primitives are covered here.

beforeAll(() => {
  Object.defineProperties(HTMLDialogElement.prototype, {
    showModal: { configurable: true, value(this: HTMLDialogElement) { this.open = true; } },
    close: { configurable: true, value(this: HTMLDialogElement) { this.open = false; } },
  });
});

afterEach(cleanup);

test("IconButton requires an accessible name and keeps disabled buttons hit-testable", () => {
  // @ts-expect-error icon-only buttons must be given an aria-label
  void <IconButton><CloseIcon /></IconButton>;
  const onClick = vi.fn();
  render(<>
    <IconButton aria-label="Close" onClick={onClick}><CloseIcon /></IconButton>
    <IconButton aria-label="Remove" variant="secondary" size="sm" disabled><CloseIcon /></IconButton>
  </>);

  const close = screen.getByRole("button", { name: "Close" });
  expect(close.getAttribute("type")).toBe("button");
  fireEvent.click(close);
  expect(onClick).toHaveBeenCalledOnce();
  const remove = screen.getByRole("button", { name: "Remove" });
  expect((remove as HTMLButtonElement).disabled).toBe(true);
  expect(remove.className).toContain("disabled:cursor-not-allowed");
  expect(remove.className).not.toContain("pointer-events-none");
});

test("DataTable renders native table semantics with column and row headers", () => {
  render(
    <DataTable aria-label="Runtimes" density="compact">
      <TableHead>
        <TableHeaderCell>Machine</TableHeaderCell>
        <TableHeaderCell align="end">Runs</TableHeaderCell>
      </TableHead>
      <TableBody>
        <TableRow>
          <TableHeaderCell scope="row">Mac mini</TableHeaderCell>
          <TableCell numeric>1,024</TableCell>
        </TableRow>
      </TableBody>
    </DataTable>,
  );

  const table = screen.getByRole("table", { name: "Runtimes" });
  expect(table.parentElement?.className).toContain("overflow-x-auto");
  const [header, row] = within(table).getAllByRole("row");
  expect(within(header!).getAllByRole("columnheader").map(cell => cell.textContent)).toEqual(["Machine", "Runs"]);
  expect(within(row!).getByRole("rowheader").textContent).toBe("Mac mini");
  const cell = within(row!).getByRole("cell");
  expect(cell.tagName).toBe("TD");
  expect(cell.className).toContain("tabular-nums");
  expect(cell.className).toContain("px-3");
});

test("ConfirmDialog labels the confirm button with confirmLabel, defaulting to the title", () => {
  const onConfirm = vi.fn();
  const { rerender } = render(<ConfirmDialog title="Delete view" cancelLabel="Cancel" pending={false}
    onConfirm={onConfirm} onClose={vi.fn()}>Body</ConfirmDialog>);
  expect(screen.getByRole("button", { name: "Delete view" })).toBeTruthy();

  rerender(<ConfirmDialog title="Delete view" confirmLabel="Delete" cancelLabel="Cancel" pending={false}
    onConfirm={onConfirm} onClose={vi.fn()}>Body</ConfirmDialog>);
  fireEvent.click(screen.getByRole("button", { name: "Delete" }));
  expect(onConfirm).toHaveBeenCalledOnce();
  expect(screen.getByRole("dialog", { name: "Delete view" })).toBeTruthy();
});

test("useModalDialog ignores Escape and reopens native closes while busy", () => {
  const onClose = vi.fn();
  const { rerender } = render(<Dialog title="Saving" busy onClose={onClose}>Body</Dialog>);
  const dialog = screen.getByRole("dialog", { name: "Saving" }) as HTMLDialogElement;
  expect(dialog.open).toBe(true);

  fireEvent(dialog, new Event("cancel", { cancelable: true }));
  dialog.close();
  fireEvent(dialog, new Event("close"));
  expect(dialog.open).toBe(true);
  expect(onClose).not.toHaveBeenCalled();

  rerender(<Dialog title="Saving" onClose={onClose}>Body</Dialog>);
  fireEvent(dialog, new Event("cancel", { cancelable: true }));
  expect(onClose).toHaveBeenCalledOnce();
});

test("Escape in a dialog opened inside another closes only the inner one", () => {
  const outer = vi.fn();
  const inner = vi.fn();
  render(<PanelDialog label="Settings" onClose={outer}><Dialog title="New property" onClose={inner}>Body</Dialog></PanelDialog>);
  const dialog = screen.getByRole("dialog", { name: "New property" }) as HTMLDialogElement;
  fireEvent(dialog, new Event("cancel", { cancelable: true }));
  dialog.close();
  fireEvent(dialog, new Event("close"));
  expect(inner).toHaveBeenCalled();
  expect(outer).not.toHaveBeenCalled();
});

test("IconPicker selects a preset, supports custom input and clearing, and closes on Escape", () => {
  const onChange = vi.fn();
  const { rerender } = render(
    <IconPicker label="Icon" value="" presets={["🚀", "💡"]} customLabel="Custom icon" clearLabel="No icon" onChange={onChange} />,
  );
  const trigger = screen.getByRole("button", { name: "Icon" });
  expect(trigger.getAttribute("aria-expanded")).toBe("false");
  fireEvent.click(trigger);
  expect(trigger.getAttribute("aria-expanded")).toBe("true");
  fireEvent.click(screen.getByRole("button", { name: "🚀" }));
  expect(onChange).toHaveBeenCalledWith("🚀");
  expect(trigger.getAttribute("aria-expanded")).toBe("false");

  rerender(
    <IconPicker label="Icon" value="🚀" presets={["🚀", "💡"]} customLabel="Custom icon" clearLabel="No icon" onChange={onChange} />,
  );
  fireEvent.click(trigger);
  fireEvent.change(screen.getByLabelText("Custom icon"), { target: { value: "A" } });
  expect(onChange).toHaveBeenCalledWith("A");
  fireEvent.keyDown(screen.getByLabelText("Custom icon"), { key: "Escape" });
  expect(trigger.getAttribute("aria-expanded")).toBe("false");

  fireEvent.click(trigger);
  fireEvent.keyDown(trigger, { key: "Escape" });
  expect(trigger.getAttribute("aria-expanded")).toBe("false");

  fireEvent.click(trigger);
  fireEvent.click(screen.getByRole("button", { name: "No icon" }));
  expect(onChange).toHaveBeenCalledWith("");
});

test("PropertyChip opens a single-select menu and reports selection", () => {
  const onSelect = vi.fn();
  render(
    <PropertyChip
      label="Priority"
      value="none"
      display="No priority"
      options={[{ id: "none", label: "No priority" }, { id: "high", label: "High" }]}
      onSelect={onSelect}
    />,
  );
  const button = screen.getByRole("button", { name: "Priority" });
  expect(button.textContent).toBe("No priority");
  fireEvent.click(button);
  fireEvent.click(within(screen.getByRole("menu", { name: "Priority" })).getByRole("menuitemradio", { name: "High" }));
  expect(onSelect).toHaveBeenCalledWith("high");
});

test("Tooltip describes its trigger after a hover delay or at once on focus, and Escape hides it", () => {
  vi.useFakeTimers();
  try {
    render(<Tooltip content="Enter to send"><button type="button" aria-label="Send">↑</button></Tooltip>);
    const send = screen.getByRole("button", { name: "Send" });
    fireEvent.pointerEnter(send.parentElement!, { pointerType: "mouse" });
    act(() => { vi.advanceTimersByTime(200); });
    expect(screen.queryByRole("tooltip")).toBeNull();
    act(() => { vi.advanceTimersByTime(400); });
    expect(screen.getByRole("tooltip").textContent).toBe("Enter to send");
    expect(send.getAttribute("aria-describedby")).toBe(screen.getByRole("tooltip").id);
    fireEvent.pointerLeave(send.parentElement!, { pointerType: "mouse" });
    expect(screen.queryByRole("tooltip")).toBeNull();
    expect(send.getAttribute("aria-describedby")).toBeNull();

    fireEvent.focus(send);
    expect(screen.getByRole("tooltip")).toBeTruthy();
    fireEvent.keyDown(send, { key: "Escape" });
    expect(screen.queryByRole("tooltip")).toBeNull();
    // The accessible name stays the trigger's own.
    expect(screen.getByRole("button", { name: "Send" })).toBe(send);
  } finally {
    vi.useRealTimers();
  }
});
