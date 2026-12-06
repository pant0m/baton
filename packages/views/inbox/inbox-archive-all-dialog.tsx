import { ConfirmDialog } from "@baton/ui";
import { t } from "../i18n";

export default function InboxArchiveAllDialog({ count, pending, error, onConfirm, onClose }: {
  count: number;
  pending: boolean;
  error?: string;
  onConfirm: () => void;
  onClose: () => void;
}) {
  return (
    <ConfirmDialog title={t("inboxArchiveAllTitle", { count })} confirmLabel={t("inboxArchive")} cancelLabel={t("cancel")}
      pending={pending} error={error} onConfirm={onConfirm} onClose={onClose}>
      <p className="text-control text-muted">{t("inboxArchiveAllBody")}</p>
    </ConfirmDialog>
  );
}
