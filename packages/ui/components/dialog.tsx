import { useId, useLayoutEffect, useRef, type ComponentProps, type ReactNode, type SyntheticEvent } from "react";
import { Button } from "./button";
import { CloseIcon } from "./icons";
import { dialogMotionClassName } from "./motion";

const widths = {
  md: "max-w-md",
  lg: "max-w-md sm:max-w-2xl",
  xl: "max-w-md sm:max-w-4xl h-[min(44rem,85vh)]",
} as const;

export type DialogSize = keyof typeof widths;

/**
 * Modal lifecycle for a native `<dialog>`: opens it on mount, closes it on unmount, and routes Escape and native
 * closes to `onClose`. While `busy`, Escape is ignored and a native close reopens the dialog so pending work keeps
 * its surface. Spread the result onto the `<dialog>`.
 */
export function useModalDialog({ onClose, busy = false }: { onClose: () => void; busy?: boolean }) {
  const ref = useRef<HTMLDialogElement>(null);

  useLayoutEffect(() => {
    const dialog = ref.current;
    dialog?.showModal();
    return () => dialog?.close();
  }, []);

  return {
    ref,
    // React passes a nested dialog's cancel and close on to the dialogs around it; each answers only its own.
    onCancel: (event: SyntheticEvent<HTMLDialogElement>) => {
      if (event.target !== event.currentTarget) return;
      event.preventDefault();
      if (!busy) onClose();
    },
    onClose: (event: SyntheticEvent<HTMLDialogElement>) => {
      const dialog = event.currentTarget;
      if (event.target !== dialog || dialog.open) return;
      if (busy) dialog.showModal();
      else onClose();
    },
  };
}

// The dialog is a height-capped flex column so DialogBody can be the only scroller.
// Do not add transform, filter or contain here: fixed-position popups inside rely on the viewport as containing block.
export function Dialog({ title, header, headerActions, children, onClose, busy, size = "md", closeLabel }: {
  title: string;
  /** Optional custom header content (e.g. a breadcrumb). `title` remains the dialog's accessible name. */
  header?: ReactNode;
  headerActions?: ReactNode;
  children: ReactNode;
  onClose: () => void;
  busy?: boolean;
  size?: DialogSize;
  closeLabel?: string;
}) {
  const heading = useId();
  const modal = useModalDialog({ onClose, busy });

  return (
    <dialog {...modal} aria-labelledby={heading} className={`m-auto max-h-[85vh] w-[calc(100%-2rem)] flex-col rounded-panel border border-divider bg-surface p-5 text-ink shadow-(--shadow-popover) backdrop:bg-scrim backdrop:backdrop-blur-[2px] open:flex ${dialogMotionClassName} ${widths[size]}`}>
      <div className="mb-4 flex shrink-0 items-center justify-between gap-2">
        {header ? (
          <>
            <h2 id={heading} className="sr-only">{title}</h2>
            <div className="min-w-0">{header}</div>
          </>
        ) : (
          <h2 id={heading} className="text-heading font-semibold tracking-tight">{title}</h2>
        )}
        {(headerActions || closeLabel) && (
          <div className="flex shrink-0 items-center gap-1">
            {headerActions}
            {closeLabel && <Button variant="ghost" size="sm" aria-label={closeLabel} onClick={onClose} disabled={busy}><CloseIcon /></Button>}
          </div>
        )}
      </div>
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
  const modal = useModalDialog({ onClose });

  return (
    <dialog {...modal} aria-label={label} className={`m-auto h-[min(52rem,calc(100dvh-3rem))] max-h-none w-[min(72rem,calc(100vw-3rem))] max-w-none overflow-hidden rounded-panel border border-divider bg-surface p-0 text-ink shadow-(--shadow-popover) backdrop:bg-scrim backdrop:backdrop-blur-[2px] open:flex max-md:h-dvh max-md:w-screen max-md:rounded-none max-md:border-0 ${dialogMotionClassName}`}>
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
  return <div data-dialog-footer="" className="flex shrink-0 flex-wrap items-center justify-end gap-2 border-t border-divider pt-4">{children}</div>;
}
