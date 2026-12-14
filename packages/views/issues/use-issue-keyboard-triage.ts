import { paths, type Issue } from "@baton/core";
import { createContext, useCallback, useContext, useEffect, useRef, useState, useSyncExternalStore, type RefObject } from "react";
import { useNavigation } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { isGlobalChordPending, shouldIgnorePageShortcut } from "../shared/shortcut-guard";
import { boardNeighbor } from "./board-cursor";

export type IssueQuickTriageMode = "status" | "assignee" | "priority" | "labels";

export interface IssueKeyboardFocusStore {
  get: () => string | null;
  set: (nextId: string | null) => void;
  subscribeIssue: (issueId: string, listener: () => void) => () => void;
  subscribeAll: (listener: () => void) => () => void;
}

export function createIssueKeyboardFocusStore(): IssueKeyboardFocusStore {
  let currentId: string | null = null;
  const issueListeners = new Map<string, Set<() => void>>();
  const globalListeners = new Set<() => void>();

  const notifyIssue = (issueId: string | null) => {
    if (!issueId) return;
    const listeners = issueListeners.get(issueId);
    if (!listeners) return;
    for (const listener of listeners) listener();
  };

  return {
    get: () => currentId,
    set: (nextId: string | null) => {
      if (Object.is(currentId, nextId)) return;
      const prevId = currentId;
      currentId = nextId;
      notifyIssue(prevId);
      notifyIssue(nextId);
      for (const listener of globalListeners) listener();
    },
    subscribeIssue: (issueId: string, listener: () => void) => {
      let listeners = issueListeners.get(issueId);
      if (!listeners) {
        listeners = new Set();
        issueListeners.set(issueId, listeners);
      }
      listeners.add(listener);
      return () => {
        const existing = issueListeners.get(issueId);
        if (!existing) return;
        existing.delete(listener);
        if (existing.size === 0) issueListeners.delete(issueId);
      };
    },
    subscribeAll: (listener: () => void) => {
      globalListeners.add(listener);
      return () => {
        globalListeners.delete(listener);
      };
    },
  };
}

const noopUnsubscribe = () => {};

export const IssueKeyboardFocusContext = createContext<IssueKeyboardFocusStore | null>(null);

export function useIsIssueKeyboardFocused(issueId: string): boolean {
  const store = useContext(IssueKeyboardFocusContext);
  const subscribe = useCallback(
    (onStoreChange: () => void) => (store ? store.subscribeIssue(issueId, onStoreChange) : noopUnsubscribe),
    [store, issueId],
  );
  return useSyncExternalStore(
    subscribe,
    () => (store ? store.get() === issueId : false),
    () => false,
  );
}

const INTERACTIVE_ENTER_SELECTOR = [
  "button",
  "a",
  "input",
  "select",
  "textarea",
  "summary",
  '[role="button"]',
  '[role="link"]',
  '[role="menuitem"]',
  '[role="menuitemcheckbox"]',
  '[role="menuitemradio"]',
  '[role="option"]',
  '[role="tab"]',
].join(", ");

function getVisibleIssueElements(surface: HTMLElement | null): HTMLElement[] {
  if (!surface) return [];
  const raw = Array.from(surface.querySelectorAll<HTMLElement>("[data-issue-id]"));
  const seen = new Set<string>();
  const result: HTMLElement[] = [];
  for (const el of raw) {
    const id = el.dataset.issueId;
    if (!id || seen.has(id)) continue;
    if (el.closest('[hidden], .hidden, [aria-hidden="true"], [data-collapsed="true"]')) continue;
    seen.add(id);
    result.push(el);
  }
  return result;
}

/** Visible card IDs per board column in the focused card's row of columns (its swimlane, if any). */
function boardColumnsAround(surface: HTMLElement, card: HTMLElement): string[][] | undefined {
  const column = card.closest("[data-board-column]");
  if (!column) return undefined;
  const lane = column.closest("[data-swimlane-id]");
  return Array.from(surface.querySelectorAll<HTMLElement>("[data-board-column]"))
    .filter(candidate => candidate.closest("[data-swimlane-id]") === lane)
    .map(candidate => getVisibleIssueElements(candidate).flatMap(el => el.dataset.issueId ? [el.dataset.issueId] : []));
}

export function useIssueKeyboardTriage({
  rootRef,
  findIssueById,
  onOpenCreate,
  onTogglePeek,
}: {
  rootRef: RefObject<HTMLElement | null>;
  findIssueById: (id: string) => Issue | undefined;
  onOpenCreate: () => void;
  onTogglePeek?: (issue: Issue) => void;
}) {
  const { slug } = useWorkspace();
  const navigation = useNavigation();
  const [focusStore] = useState(createIssueKeyboardFocusStore);
  const [triageMode, setTriageMode] = useState<IssueQuickTriageMode | null>(null);

  const setFocusedIssueId = useCallback((nextId: string | null) => {
    focusStore.set(nextId);
  }, [focusStore]);

  // Only subscribe the page shell when quick triage is open so J/K cursor movement
  // updates only the outgoing and incoming card instead of re-rendering the whole board.
  const subscribeForTriage = useCallback(
    (onStoreChange: () => void) => (triageMode !== null ? focusStore.subscribeAll(onStoreChange) : noopUnsubscribe),
    [focusStore, triageMode],
  );
  const triageFocusedId = useSyncExternalStore(
    subscribeForTriage,
    () => (triageMode !== null ? focusStore.get() : null),
    () => null,
  );

  const latestRef = useRef({
    slug,
    navigation,
    findIssueById,
    onOpenCreate,
    onTogglePeek,
  });
  latestRef.current = {
    slug,
    navigation,
    findIssueById,
    onOpenCreate,
    onTogglePeek,
  };

  useEffect(() => {
    function onKeyDown(event: KeyboardEvent) {
      if (shouldIgnorePageShortcut(event) || isGlobalChordPending()) return;
      const surface = rootRef.current;
      if (!surface) return;

      const currentFocusedId = focusStore.get();
      const {
        slug: currentSlug,
        navigation: currentNav,
        findIssueById: resolveIssue,
        onOpenCreate: openCreate,
        onTogglePeek: togglePeek,
      } = latestRef.current;

      if (event.key === "Escape") {
        if (currentFocusedId !== null) {
          event.preventDefault();
          setFocusedIssueId(null);
        }
        return;
      }

      if (event.key === " " || event.code === "Space") {
        if (!currentFocusedId || !togglePeek) return;
        const targetEl = event.target instanceof Element ? event.target : null;
        const activeEl = surface.ownerDocument.activeElement instanceof Element
          ? surface.ownerDocument.activeElement
          : null;
        if (
          targetEl?.closest(INTERACTIVE_ENTER_SELECTOR) ||
          activeEl?.closest(INTERACTIVE_ENTER_SELECTOR)
        ) {
          return;
        }
        const visibleElements = getVisibleIssueElements(surface);
        if (!visibleElements.some(el => el.dataset.issueId === currentFocusedId)) return;
        const focusedIssue = resolveIssue(currentFocusedId);
        if (!focusedIssue) return;
        event.preventDefault();
        togglePeek(focusedIssue);
        return;
      }

      if (event.key === "Enter") {
        if (!currentFocusedId) return;
        const targetEl = event.target instanceof Element ? event.target : null;
        const activeEl = surface.ownerDocument.activeElement instanceof Element
          ? surface.ownerDocument.activeElement
          : null;
        if (
          targetEl?.closest(INTERACTIVE_ENTER_SELECTOR) ||
          activeEl?.closest(INTERACTIVE_ENTER_SELECTOR)
        ) {
          return;
        }
        const visibleElements = getVisibleIssueElements(surface);
        if (!visibleElements.some(el => el.dataset.issueId === currentFocusedId)) return;
        const focusedIssue = resolveIssue(currentFocusedId);
        if (!focusedIssue) return;
        event.preventDefault();
        currentNav.push(paths.issue(currentSlug, focusedIssue.identifier));
        return;
      }

      if (event.key === "ArrowLeft" || event.key === "ArrowRight") {
        if (!currentFocusedId || event.altKey || event.metaKey || event.ctrlKey || event.shiftKey) return;
        const card = getVisibleIssueElements(surface).find(el => el.dataset.issueId === currentFocusedId);
        const columns = card && boardColumnsAround(surface, card);
        const nextId = columns && boardNeighbor(columns, currentFocusedId, event.key === "ArrowRight" ? 1 : -1);
        if (!nextId) return;
        event.preventDefault();
        setFocusedIssueId(nextId);
        getVisibleIssueElements(surface).find(el => el.dataset.issueId === nextId)
          ?.scrollIntoView?.({ block: "nearest", inline: "nearest" });
        return;
      }

      const key = event.key.toLowerCase();

      if (key === "j" || key === "k") {
        const elements = getVisibleIssueElements(surface);
        if (elements.length === 0) return;
        const currentIndex = currentFocusedId
          ? elements.findIndex(el => el.dataset.issueId === currentFocusedId)
          : -1;
        const nextIndex = key === "j"
          ? (currentIndex < 0 ? 0 : Math.min(elements.length - 1, currentIndex + 1))
          : (currentIndex < 0 ? elements.length - 1 : Math.max(0, currentIndex - 1));
        const target = elements[nextIndex];
        const nextId = target?.dataset.issueId;
        if (!target || !nextId) return;
        event.preventDefault();
        setFocusedIssueId(nextId);
        target.scrollIntoView?.({ block: "nearest" });
        return;
      }

      if (key === "c") {
        event.preventDefault();
        openCreate();
        return;
      }

      if (key === "s" || key === "a" || key === "p" || key === "l") {
        if (!currentFocusedId) return;
        const visibleElements = getVisibleIssueElements(surface);
        if (!visibleElements.some(el => el.dataset.issueId === currentFocusedId)) return;
        const focusedIssue = resolveIssue(currentFocusedId);
        if (!focusedIssue) return;
        event.preventDefault();
        setTriageMode(
          key === "s"
            ? "status"
            : key === "a"
              ? "assignee"
              : key === "p"
                ? "priority"
                : "labels",
        );
      }
    }

    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [focusStore, rootRef, setFocusedIssueId]);

  const focusedIssue = triageFocusedId ? findIssueById(triageFocusedId) : undefined;

  return {
    focusStore,
    setFocusedIssueId,
    focusedIssue,
    triageMode,
    closeTriage: () => setTriageMode(null),
  };
}
