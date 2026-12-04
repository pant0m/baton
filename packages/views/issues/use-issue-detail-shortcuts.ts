import { useEffect, useRef } from "react";
import { isGlobalChordPending, shouldIgnorePageShortcut } from "../shared/shortcut-guard";

export type IssueDetailDialogMode =
  | "status"
  | "assignee"
  | "priority"
  | "labels"
  | "project"
  | "dates"
  | "quick-actions";

const OPEN_MODAL_SELECTOR = 'dialog[open], [role="dialog"], [role="alertdialog"]';

export function useIssueDetailShortcuts({
  onOpenDialog,
  onFocusComposer,
  onToggleSidebar,
}: {
  onOpenDialog: (mode: IssueDetailDialogMode) => void;
  onFocusComposer: () => void;
  onToggleSidebar: () => void;
}) {
  const callbacks = useRef({ onOpenDialog, onFocusComposer, onToggleSidebar });
  callbacks.current = { onOpenDialog, onFocusComposer, onToggleSidebar };

  useEffect(() => {
    function onKeyDown(event: KeyboardEvent) {
      if (event.defaultPrevented || event.repeat || event.isComposing || event.keyCode === 229) return;

      if ((event.metaKey || event.ctrlKey) && !event.altKey && !event.shiftKey && event.key === "/") {
        if (document.querySelector(OPEN_MODAL_SELECTOR) !== null) return;
        event.preventDefault();
        callbacks.current.onToggleSidebar();
        return;
      }

      if (shouldIgnorePageShortcut(event, { allowShift: true }) || isGlobalChordPending()) return;

      const key = event.key.toLowerCase();
      if (event.shiftKey) {
        if (key === "p") {
          event.preventDefault();
          callbacks.current.onOpenDialog("project");
        } else if (key === "d") {
          event.preventDefault();
          callbacks.current.onOpenDialog("dates");
        }
        return;
      }

      if (key === "s") {
        event.preventDefault();
        callbacks.current.onOpenDialog("status");
      } else if (key === "a") {
        event.preventDefault();
        callbacks.current.onOpenDialog("assignee");
      } else if (key === "p") {
        event.preventDefault();
        callbacks.current.onOpenDialog("priority");
      } else if (key === "l") {
        event.preventDefault();
        callbacks.current.onOpenDialog("labels");
      } else if (key === "q") {
        event.preventDefault();
        callbacks.current.onOpenDialog("quick-actions");
      } else if (key === "r") {
        event.preventDefault();
        callbacks.current.onFocusComposer();
      }
    }

    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, []);
}
