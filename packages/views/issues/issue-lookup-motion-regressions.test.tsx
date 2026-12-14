import { IssueSchema, type Issue } from "@baton/core";
import {
  buttonBaseClassName,
  Drawer,
  floatingBarEnterClassName,
  inlineRevealClassName,
  NavTabs,
  popoverEnterClassName,
  SegmentedControl,
  Switch,
  topBannerEnterClassName,
} from "@baton/ui";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { useState } from "react";
import { afterEach, beforeAll, expect, test, vi } from "vitest";
import { WorkspaceGuard } from "../platform/workspace-guard";
import { AuthGuard } from "../shared/auth-guard";
import { me, setup, workspace } from "../test-support";
import { IssueLookupInput } from "./issue-lookup-input";

beforeAll(() => {
  Object.defineProperties(HTMLDialogElement.prototype, {
    showModal: {
      configurable: true,
      value(this: HTMLDialogElement) {
        this.open = true;
      },
    },
    close: {
      configurable: true,
      value(this: HTMLDialogElement) {
        this.open = false;
      },
    },
  });
});

afterEach(() => {
  vi.restoreAllMocks();
});

function makeIssue(id: string, num: number, identifier: string, title: string): Issue {
  return IssueSchema.parse({
    id,
    workspace_id: workspace.id,
    project_id: null,
    parent_id: null,
    number: num,
    identifier,
    title,
    description: "",
    status_key: "todo",
    priority: "medium",
    position: 1000,
    creator: { type: "member", id: me.user.id },
    owner_id: me.user.id,
    assignee: null,
    labels: [],
    start_date: null,
    due_date: null,
    sub_issue_count: 0,
    sub_issue_done_count: 0,
    unread: false,
    revision: 1,
    created_at: "2026-12-01T00:00:00Z",
    updated_at: "2026-12-01T00:00:00Z",
  });
}

test("IssueLookupInput hides stale results during debounce, keeps combobox focus after pick, and re-searches on further typing", async () => {
  const issue1 = makeIssue("11111111-1111-4111-8111-111111111111", 1, "ACM-1", "First parent");
  const issue12 = makeIssue("22222222-2222-4222-8222-222222222222", 12, "ACM-12", "Twelfth parent");
  const picked: string[] = [];

  const listIssues = vi.fn().mockImplementation(async (params?: { q?: string }) => {
    const q = params?.q ?? "";
    if (q === "ACM-1") return { issues: [issue1], nextCursor: null };
    if (q === "ACM-12") return { issues: [issue12], nextCursor: null };
    return { issues: [], nextCursor: null };
  });

  function Harness() {
    const [val, setVal] = useState("");
    return (
      <AuthGuard>
        <WorkspaceGuard slug={workspace.slug}>
          <IssueLookupInput
            aria-label="Parent lookup"
            value={val}
            onValueChange={setVal}
            onPickIssue={item => picked.push(item.identifier)}
          />
        </WorkspaceGuard>
      </AuthGuard>
    );
  }

  setup(<Harness />, { cachedMe: me, api: { listIssues } });
  const input = await screen.findByRole<HTMLInputElement>("combobox", { name: "Parent lookup" });
  expect(input.getAttribute("aria-expanded")).toBe("false");

  fireEvent.focus(input);
  fireEvent.change(input, { target: { value: "ACM-1" } });
  expect(await screen.findByRole("option", { name: /ACM-1/u })).toBeTruthy();
  expect(input.getAttribute("aria-expanded")).toBe("true");

  // Typing "ACM-12" enters the 150ms debounce window; Enter immediately must NOT pick stale "ACM-1".
  fireEvent.change(input, { target: { value: "ACM-12" } });
  expect(screen.queryByRole("listbox")).toBeNull();
  expect(input.getAttribute("aria-expanded")).toBe("false");
  fireEvent.keyDown(input, { key: "Enter" });
  expect(picked).toEqual([]);

  // Once debounce + fetch settle for "ACM-12", Enter selects "ACM-12".
  expect(await screen.findByRole("option", { name: /ACM-12/u })).toBeTruthy();
  fireEvent.keyDown(input, { key: "Enter" });
  expect(picked).toEqual(["ACM-12"]);
  expect(input.getAttribute("aria-expanded")).toBe("false");

  // Input never lost focus, so typing again reopens search without requiring blur/focus.
  fireEvent.change(input, { target: { value: "ACM-1" } });
  expect(await screen.findByRole("option", { name: /First parent/u })).toBeTruthy();
});

test("shared motion primitives include Tailwind v4 standalone translate/scale transition properties and Drawer avoids dialog transforms", () => {
  expect(popoverEnterClassName()).toContain("translate");
  expect(popoverEnterClassName()).toContain("scale");
  expect(floatingBarEnterClassName).toContain("translate");
  expect(topBannerEnterClassName).toContain("translate");
  expect(inlineRevealClassName).toContain("translate");
  expect(buttonBaseClassName).toContain("scale");

  const { container, unmount } = render(
    <>
      <Switch aria-label="Demo switch" checked onChange={() => undefined} />
      <Drawer id="demo-drawer" label="Demo drawer" closeLabel="Close" onClose={() => undefined}>
        <p>Body</p>
      </Drawer>
    </>,
  );

  const switchSpans = container.querySelectorAll("span");
  const thumb = Array.from(switchSpans).find(el => el.className.includes("translate-x-"));
  expect(thumb?.className).toContain("translate");

  const dialog = screen.getByRole("dialog", { name: "Demo drawer" });
  expect(dialog.className).not.toMatch(/translate-|scale-|rotate-|transition-transform|contain-|filter/u);
  unmount();
});

test("NavTabs and SegmentedControl preserve sliding transition when ResizeObserver fires initial callback with unchanged geometry", async () => {
  const callbacks = new Set<ResizeObserverCallback>();
  const OriginalResizeObserver = globalThis.ResizeObserver;

  class MockResizeObserver {
    private cb: ResizeObserverCallback;
    constructor(cb: ResizeObserverCallback) {
      this.cb = cb;
      callbacks.add(cb);
    }
    observe() {
      // Simulate browsers firing initial observation asynchronously right after observe().
      queueMicrotask(() => {
        if (callbacks.has(this.cb)) {
          this.cb([], this as unknown as ResizeObserver);
        }
      });
    }
    unobserve() {}
    disconnect() {
      callbacks.delete(this.cb);
    }
  }
  globalThis.ResizeObserver = MockResizeObserver as unknown as typeof ResizeObserver;

  try {
    let tabWidths = [80, 96];
    vi.spyOn(HTMLElement.prototype, "offsetWidth", "get").mockImplementation(function (this: HTMLElement) {
      if (this.tagName === "A" || this.tagName === "BUTTON") {
        return this.textContent?.includes("Two") ? tabWidths[1]! : tabWidths[0]!;
      }
      return 240;
    });
    vi.spyOn(HTMLElement.prototype, "offsetHeight", "get").mockReturnValue(26);
    vi.spyOn(HTMLElement.prototype, "offsetLeft", "get").mockImplementation(function (this: HTMLElement) {
      return this.textContent?.includes("Two") ? 84 : 2;
    });

    function TabsHarness() {
      const [active, setActive] = useState<"one" | "two">("one");
      return (
        <div>
          <NavTabs
            label="Demo tabs"
            onNavigate={href => setActive(href === "#two" ? "two" : "one")}
            items={[
              { key: "one", label: "One", href: "#one", active: active === "one" },
              { key: "two", label: "Two", href: "#two", active: active === "two" },
            ]}
          />
          <SegmentedControl
            label="Demo segments"
            value={active}
            onChange={setActive}
            options={[
              { value: "one", label: "One" },
              { value: "two", label: "Two" },
            ]}
          />
        </div>
      );
    }

    const { container } = render(<TabsHarness />);
    fireEvent.click(screen.getByRole("link", { name: "Two" }));

    // Flush microtask ResizeObserver initial notification.
    await act(async () => {
      await Promise.resolve();
    });

    const navIndicator = container.querySelector("nav > span[aria-hidden='true']");
    const pillIndicator = container.querySelector("[role='group'] > span[aria-hidden='true']");
    expect(navIndicator?.className).toContain("transition-[transform,width]");
    expect(pillIndicator?.className).toContain("transition-[transform,width,height]");

    // Now genuinely resize the active tab and notify ResizeObserver: transition class drops to snap cleanly.
    tabWidths = [80, 128];
    await act(async () => {
      for (const cb of callbacks) cb([], {} as ResizeObserver);
    });
    await waitFor(() => {
      expect(navIndicator?.className).not.toContain("transition-[transform,width]");
      expect(pillIndicator?.className).not.toContain("transition-[transform,width,height]");
    });
  } finally {
    globalThis.ResizeObserver = OriginalResizeObserver;
  }
});
