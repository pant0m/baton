import { useLayoutEffect, useRef, type ReactNode } from "react";
import { useModalDialog } from "./dialog";
import { IconButton } from "./icon-button";
import { CloseIcon } from "./icons";

export function Drawer({ id, label, closeLabel, onClose, children }: {
  id: string;
  label: string;
  closeLabel: string;
  onClose: () => void;
  children: ReactNode;
}) {
  const modal = useModalDialog({ onClose });
  const closeButton = useRef<HTMLButtonElement>(null);
  useLayoutEffect(() => closeButton.current?.focus(), []);

  return (
    <dialog {...modal} id={id} aria-label={label}
      onClick={event => {
        if (event.target === event.currentTarget) onClose();
      }}
      className="fixed inset-y-0 left-0 m-0 h-dvh max-h-none w-72 max-w-[calc(100%-2rem)] overflow-hidden
        border-r border-divider bg-chrome p-0 text-ink shadow-(--shadow-popover) backdrop:bg-scrim backdrop:backdrop-blur-[2px]
        transition-transform starting:-translate-x-full motion-reduce:transition-none">
      <div className="flex size-full flex-col gap-4 overflow-y-auto p-3">
        <IconButton ref={closeButton} className="self-end" aria-label={closeLabel} autoFocus onClick={onClose}>
          <CloseIcon />
        </IconButton>
        {children}
      </div>
    </dialog>
  );
}
