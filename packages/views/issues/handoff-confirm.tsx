import { ConfirmDialog } from "@baton/ui";
import { format, t } from "../i18n";
import { formatSquads } from "../i18n/zh-squads";

export function HandoffConfirm({ member, status, handlerType = "member", onClose, onConfirm }: {
  member: string;
  status: string;
  handlerType?: "member" | "agent" | "squad";
  onClose: () => void;
  onConfirm: () => void;
}) {
  return <ConfirmDialog title={t("issueConfirmMove")} cancelLabel={t("cancel")} pending={false}
    onClose={onClose} onConfirm={onConfirm}>
    <p className="text-muted">
      {handlerType === "squad"
        ? formatSquads("issueHandoffSquadMove", { squad: member, status })
        : format(t("issueHandoffMove"), { member, status })}
    </p>
  </ConfirmDialog>;
}
