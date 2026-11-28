import { useId, useLayoutEffect, useRef, type ComponentProps, type ReactNode } from "react";

const widths = {
  md: "max-w-md",
  lg: "max-w-md sm:max-w-2xl",
} as const;

export type DialogSize = keyof typeof widths;

// The dialog is a height-capped flex column so DialogBody can be the only scroller.
// Do not add transform, filter or contain here: fixed-position popups inside rely on the viewport as containing block.
export function Dialog({ title, children, onClose, busy, size = "md" }: {
  title: string;
  children: ReactNode;
  onClose: () => void;
  busy?: boolean;
  size?: DialogSize;
}) {
  const heading = useId();
  const dialogRef = useRef<HTMLDialogElement>(null);

  useLayoutEffect(() => {
    const dialog = dialogRef.current;
    dialog?.showModal();
    return () => dialog?.close();
  }, []);

  return (
    <dialog ref={dialogRef} aria-labelledby={heading} onCancel={(event) => {
      event.preventDefault();
      if (!busy) onClose();
    }} onClose={(event) => {
      const dialog = event.currentTarget;
      if (dialog.open) return;
      if (busy) dialog.showModal();
      else onClose();
    }} className={`m-auto max-h-[85vh] w-[calc(100%-2rem)] flex-col rounded-panel border border-divider bg-surface p-5 text-ink shadow-(--shadow-popover) backdrop:bg-scrim backdrop:backdrop-blur-[2px] open:flex ${widths[size]}`}>
      <h2 id={heading} className="mb-4 shrink-0 text-heading font-semibold tracking-tight">{title}</h2>
      {children}
    </dialog>
  );
}

// A large modal surface without Dialog's title and padding, for multi-pane panels that bring their own chrome.
// Children are laid out as a flex row; on narrow screens the panel fills the viewport.
export function PanelDialog({ label, children, onClose }: {
  label: string;
  children: ReactNode;
  onClose: () => void;
}) {
  const dialogRef = useRef<HTMLDialogElement>(null);

  useLayoutEffect(() => {
    const dialog = dialogRef.current;
    dialog?.showModal();
    return () => dialog?.close();
  }, []);

  return (
    <dialog ref={dialogRef} aria-label={label} onCancel={(event) => {
      event.preventDefault();
      onClose();
    }} onClose={(event) => {
      if (!event.currentTarget.open) onClose();
    }} className="m-auto h-[min(52rem,calc(100dvh-3rem))] max-h-none w-[min(72rem,calc(100vw-3rem))] max-w-none overflow-hidden rounded-panel border border-divider bg-surface p-0 text-ink shadow-(--shadow-popover) backdrop:bg-scrim backdrop:backdrop-blur-[2px] open:flex max-md:h-dvh max-md:w-screen max-md:rounded-none max-md:border-0">
      {children}
    </dialog>
  );
}

export function DialogForm({ className = "", ...props }: ComponentProps<"form">) {
  return <form {...props} className={`flex min-h-0 flex-1 flex-col gap-3 ${className}`} />;
}

// A fieldset cannot be the scroller: inside a max-height flex column its scroll box never engages.
export function DialogBody({ children }: { children: ReactNode }) {
  // p-1 keeps the focus outline of edge controls inside the scrollport.
  return <div className="min-h-0 flex-1 overflow-y-auto p-1">{children}</div>;
}

export function DialogFooter({ children }: { children: ReactNode }) {
  return <div data-dialog-footer="" className="flex shrink-0 flex-wrap gap-2 border-t border-divider pt-4">{children}</div>;
}
