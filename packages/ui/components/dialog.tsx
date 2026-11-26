import { useId, useLayoutEffect, useRef, type ReactNode } from "react";

export function Dialog({ title, children, onClose, busy }: {
  title: string;
  children: ReactNode;
  onClose: () => void;
  busy?: boolean;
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
    }} className="m-auto w-[calc(100%-2rem)] max-w-md rounded-panel border border-divider bg-surface p-6 text-ink backdrop:bg-scrim">
      <h2 id={heading} className="mb-4 text-heading font-semibold">{title}</h2>
      {children}
    </dialog>
  );
}
