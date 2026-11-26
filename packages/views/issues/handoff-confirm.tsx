import { ConfirmDialog } from "@baton/ui";
import { format, t } from "../i18n";

export function HandoffConfirm({ member, status, onClose, onConfirm }: {
  member: string;
  status: string;
  onClose: () => void;
  onConfirm: () => void;
}) {
  return <ConfirmDialog title={t("issueConfirmMove")} cancelLabel={t("cancel")} pending={false}
    onClose={onClose} onConfirm={onConfirm}>
    <p className="text-muted">{format(t("issueHandoffMove"), { member, status })}</p>
  </ConfirmDialog>;
}
