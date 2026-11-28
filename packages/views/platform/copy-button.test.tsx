import { CopyButton, useCopy } from "@baton/ui";
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";

// @baton/ui has no test runner of its own; its clipboard primitives are covered here, where they are used.

function stubClipboard(writeText: (text: string) => Promise<void>) {
  Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
}

const labels = { copyLabel: "Copy", copiedLabel: "Copied", failedLabel: "Copy failed" };
const button = (name: string) => screen.getByRole("button", { name });

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

test("CopyButton copies the current value, reports success, and resets after resetMs", async () => {
  vi.useFakeTimers();
  const writeText = vi.fn().mockResolvedValue(undefined);
  stubClipboard(writeText);
  const onCopied = vi.fn();
  let value = "first";
  render(<CopyButton {...labels} value={() => value} resetMs={1_000} onCopied={onCopied} />);

  value = "read at click time";
  await act(async () => fireEvent.click(button("Copy")));
  expect(writeText).toHaveBeenCalledWith("read at click time");
  expect(onCopied).toHaveBeenCalledOnce();
  expect(button("Copied")).toBeTruthy();

  // A second copy restarts the reset window instead of stacking timers.
  await act(async () => vi.advanceTimersByTime(600));
  await act(async () => fireEvent.click(button("Copied")));
  expect(vi.getTimerCount()).toBe(1);
  await act(async () => vi.advanceTimersByTime(600));
  expect(button("Copied")).toBeTruthy();
  await act(async () => vi.advanceTimersByTime(400));
  expect(button("Copy")).toBeTruthy();
});

test("CopyButton reports a rejected or unavailable clipboard without calling onCopied", async () => {
  const onCopied = vi.fn();
  stubClipboard(vi.fn().mockRejectedValue(new Error("denied")));
  const { unmount } = render(<CopyButton {...labels} value="x" onCopied={onCopied} />);
  await act(async () => fireEvent.click(button("Copy")));
  expect(button("Copy failed")).toBeTruthy();
  unmount();

  Object.defineProperty(navigator, "clipboard", { configurable: true, value: undefined });
  render(<CopyButton copyLabel="Copy" copiedLabel="Copied" value="x" onCopied={onCopied} iconOnly />);
  await act(async () => fireEvent.click(button("Copy")));
  // Without a failed label the copy label stays; icon-only buttons keep it as the accessible name and tooltip.
  expect(button("Copy").getAttribute("title")).toBe("Copy");
  expect(button("Copy").textContent).toBe("");
  expect(onCopied).not.toHaveBeenCalled();
});

test("unmounting clears the pending reset timer and ignores a write that settles later", async () => {
  vi.useFakeTimers();
  stubClipboard(vi.fn().mockResolvedValue(undefined));
  const first = render(<CopyButton {...labels} value="x" />);
  await act(async () => fireEvent.click(button("Copy")));
  expect(vi.getTimerCount()).toBe(1);
  first.unmount();
  expect(vi.getTimerCount()).toBe(0);

  let resolve!: () => void;
  stubClipboard(() => new Promise<void>(done => { resolve = done; }));
  const errors = vi.spyOn(console, "error").mockImplementation(() => {});
  const second = render(<CopyButton {...labels} value="x" />);
  fireEvent.click(button("Copy"));
  second.unmount();
  await act(async () => resolve());
  expect(vi.getTimerCount()).toBe(0);
  expect(errors).not.toHaveBeenCalled();
  errors.mockRestore();
});

test("icon-only CopyButton announces the outcome through a status region", async () => {
  vi.useFakeTimers();
  stubClipboard(vi.fn().mockResolvedValue(undefined));
  const first = render(<CopyButton {...labels} value="x" resetMs={1_000} iconOnly />);
  const status = () => screen.getByRole("status");
  expect(status().textContent).toBe("");
  await act(async () => fireEvent.click(button("Copy")));
  expect(status().textContent).toBe("Copied");
  await act(async () => vi.advanceTimersByTime(1_000));
  expect(status().textContent).toBe("");
  first.unmount();

  stubClipboard(vi.fn().mockRejectedValue(new Error("denied")));
  const second = render(<CopyButton {...labels} value="x" iconOnly />);
  await act(async () => fireEvent.click(button("Copy")));
  expect(status().textContent).toBe("Copy failed");
  second.unmount();

  // Without a failed label nothing is announced, and labelled buttons need no extra region.
  render(<CopyButton copyLabel="Copy" copiedLabel="Copied" value="x" iconOnly />);
  await act(async () => fireEvent.click(button("Copy")));
  expect(status().textContent).toBe("");
  cleanup();
  render(<CopyButton {...labels} value="x" />);
  expect(screen.queryByRole("status")).toBeNull();
});

function Sticky() {
  const { status, copy, reset } = useCopy(null);
  return <>
    <p role="status">{status}</p>
    <button type="button" onClick={() => void copy("slow")}>slow</button>
    <button type="button" onClick={() => void copy("fast")}>fast</button>
    <button type="button" onClick={reset}>reset</button>
  </>;
}

test("useCopy(null) keeps its status until reset, and only the latest copy decides it", async () => {
  vi.useFakeTimers();
  const pending: Record<string, { resolve: () => void; reject: (error: Error) => void }> = {};
  stubClipboard(text => new Promise<void>((resolve, reject) => { pending[text] = { resolve, reject }; }));
  render(<Sticky />);

  fireEvent.click(button("slow"));
  fireEvent.click(button("fast"));
  await act(async () => pending.fast!.resolve());
  expect(screen.getByRole("status").textContent).toBe("copied");
  // The earlier write fails after the later one succeeded; the later outcome stands.
  await act(async () => pending.slow!.reject(new Error("late")));
  expect(screen.getByRole("status").textContent).toBe("copied");

  await act(async () => vi.advanceTimersByTime(60_000));
  expect(screen.getByRole("status").textContent).toBe("copied");
  expect(vi.getTimerCount()).toBe(0);
  fireEvent.click(button("reset"));
  expect(screen.getByRole("status").textContent).toBe("idle");
});
