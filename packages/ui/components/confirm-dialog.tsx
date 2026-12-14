import type { ReactNode } from "react";
import { Button } from "./button";
import { Callout } from "./callout";
import { Dialog, DialogFooter } from "./dialog";

export function ConfirmDialog({
  title, confirmLabel = title, cancelLabel, children, pending, confirmDisabled, danger = false, error, onConfirm, onClose,
}: {
  title: string;
  /** Text of the confirm button; defaults to the title. */
  confirmLabel?: string;
  cancelLabel: string;
  children: ReactNode;
  pending: boolean;
  confirmDisabled?: boolean;
  /** Styles the confirm button as a destructive action. */
  danger?: boolean;
  error?: string;
  onConfirm: () => void;
  onClose: () => void;
}) {
  return (
    <Dialog title={title} onClose={onClose} busy={pending}>
      <div className="grid gap-4">
        {children}
        {error && <Callout tone="warning" role="alert">{error}</Callout>}
        <DialogFooter>
          <Button variant="ghost" autoFocus disabled={pending} onClick={onClose}>{cancelLabel}</Button>
          <Button variant={danger ? "danger" : "primary"} loading={pending} disabled={confirmDisabled || pending} onClick={onConfirm}>{confirmLabel}</Button>
        </DialogFooter>
      </div>
    </Dialog>
  );
}
