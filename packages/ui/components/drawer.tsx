import { useLayoutEffect, useRef, type ReactNode } from "react";
import { Button } from "./button";
import { CloseIcon } from "./icons";

export function Drawer({ id, label, closeLabel, onClose, children }: {
  id: string;
  label: string;
  closeLabel: string;
  onClose: () => void;
  children: ReactNode;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  const closeButton = useRef<HTMLButtonElement>(null);
  useLayoutEffect(() => {
    const dialog = ref.current;
    dialog?.showModal();
    closeButton.current?.focus();
    return () => dialog?.close();
  }, []);

  return (
    <dialog ref={ref} id={id} aria-label={label}
      onCancel={event => {
        event.preventDefault();
        onClose();
      }}
      onClick={event => {
        if (event.target === event.currentTarget) onClose();
      }}
      className="fixed inset-y-0 left-0 m-0 h-dvh max-h-none w-72 max-w-[calc(100%-2rem)] overflow-hidden
        border-r border-divider bg-chrome p-0 text-ink shadow-(--shadow-popover) backdrop:bg-scrim backdrop:backdrop-blur-[2px]
        transition-transform starting:-translate-x-full motion-reduce:transition-none">
      <div className="flex size-full flex-col gap-4 overflow-y-auto p-3">
        <Button ref={closeButton} variant="ghost" className="size-8 shrink-0 self-end px-0!"
          aria-label={closeLabel} autoFocus onClick={onClose}>
          <CloseIcon />
        </Button>
        {children}
      </div>
    </dialog>
  );
}
