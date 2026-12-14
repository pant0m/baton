import { useLayoutEffect, useRef, type ReactNode } from "react";
import { useModalDialog } from "./dialog";
import { IconButton } from "./icon-button";
import { CloseIcon } from "./icons";
import { dialogMotionClassName } from "./motion";

export function Drawer({ id, label, closeLabel, side = "left", onClose, children }: {
  id: string;
  label: string;
  closeLabel: string;
  side?: "left" | "right";
  onClose: () => void;
  children: ReactNode;
}) {
  const modal = useModalDialog({ onClose });
  const closeButton = useRef<HTMLButtonElement>(null);
  useLayoutEffect(() => closeButton.current?.focus(), []);
  // Native `<dialog>` roots keep opacity-only motion (no transform/translate/filter/contain)
  // so fixed-positioned menus and pickers inside the drawer retain the viewport containing block.
  const edgeClass = side === "right"
    ? "right-0 left-auto border-l"
    : "left-0 border-r";

  return (
    <dialog {...modal} id={id} aria-label={label}
      onClick={event => {
        if (event.target === event.currentTarget) onClose();
      }}
      className={`fixed inset-y-0 m-0 h-dvh max-h-none w-80 max-w-[calc(100%-2rem)] overflow-hidden
        border-divider bg-chrome p-0 text-ink shadow-(--shadow-popover) backdrop:bg-scrim backdrop:backdrop-blur-[2px]
        ${dialogMotionClassName} ${edgeClass}`}>
      <div className="flex size-full flex-col gap-4 overflow-y-auto p-3">
        <IconButton ref={closeButton} className="self-end" aria-label={closeLabel} autoFocus onClick={onClose}>
          <CloseIcon />
        </IconButton>
        {children}
      </div>
    </dialog>
  );
}
