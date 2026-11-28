import type { ReactNode } from "react";
import { Button } from "./button";
import { Callout } from "./callout";
import { Dialog } from "./dialog";

export function ConfirmDialog({ title, cancelLabel, children, pending, confirmDisabled, error, onConfirm, onClose }: {
  title: string;
  cancelLabel: string;
  children: ReactNode;
  pending: boolean;
  confirmDisabled?: boolean;
  error?: string;
  onConfirm: () => void;
  onClose: () => void;
}) {
  return (
    <Dialog title={title} onClose={onClose} busy={pending}>
      <div className="grid gap-4">
        {children}
        {error && <Callout tone="warning" role="alert">{error}</Callout>}
        <div className="flex flex-wrap gap-2">
          <Button variant="ghost" autoFocus disabled={pending} onClick={onClose}>{cancelLabel}</Button>
          <Button loading={pending} disabled={confirmDisabled || pending} onClick={onConfirm}>{title}</Button>
        </div>
      </div>
    </Dialog>
  );
}
