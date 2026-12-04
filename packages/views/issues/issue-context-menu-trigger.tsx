import { IconButton, MoreHorizontalIcon, type MenuAnchor } from "@baton/ui";
import { createContext, useContext, useId, useRef, type KeyboardEvent, type MouseEvent } from "react";
import { t } from "../i18n";

export type IssueMenuRequest = {
  issueId: string;
  anchor: MenuAnchor;
  initialFocus: "first" | "last";
  reorderable?: boolean;
  previous?: string;
  next?: string;
};

export const IssueMenuContext = createContext<{
  activeId?: string;
  open: (request: IssueMenuRequest) => void;
  close: () => void;
} | null>(null);

export function useIssueMenuTrigger(
  issue: { id: string; identifier: string },
  options?: { reorderable?: boolean; previous?: string; next?: string },
) {
  const menu = useContext(IssueMenuContext);
  const trigger = useRef<HTMLButtonElement>(null);
  const id = useId();
  if (!menu) return { button: null, events: {} };

  const label = t("issueContextMenu", { name: issue.identifier });
  const expanded = menu.activeId === id;

  function open(initialFocus: IssueMenuRequest["initialFocus"], point?: MenuAnchor["point"]) {
    if (trigger.current) {
      menu?.open({
        ...options,
        issueId: issue.id,
        anchor: { trigger: trigger.current, menuId: id, point },
        initialFocus,
      });
    }
  }

  return {
    events: {
      onContextMenu: (event: MouseEvent<HTMLElement>) => {
        if (event.defaultPrevented) return;
        event.preventDefault();
        const { clientX: x, clientY: y } = event;
        open("first", x || y ? { x, y } : undefined);
      },
      onKeyDown: (event: KeyboardEvent<HTMLElement>) => {
        if (event.key !== "ContextMenu" && !(event.shiftKey && event.key === "F10")) return;
        event.preventDefault();
        open("first");
      },
    },
    button: <IconButton ref={trigger} size="sm" aria-label={label} title={label} data-issue-menu-trigger=""
      aria-haspopup="menu" aria-expanded={expanded} aria-controls={expanded ? id : undefined}
      className="text-muted opacity-70 group-hover:opacity-100 group-focus-within:opacity-100 aria-expanded:opacity-100"
      onClick={() => expanded ? menu.close() : open("first")}
      onKeyDown={event => {
        if (expanded && event.key === "Escape") {
          event.preventDefault();
          menu.close();
          return;
        }
        if (!expanded && (event.key === "ArrowDown" || event.key === "ArrowUp")) {
          event.preventDefault();
          open(event.key === "ArrowDown" ? "first" : "last");
        }
      }}>
      <MoreHorizontalIcon />
    </IconButton>,
  };
}
