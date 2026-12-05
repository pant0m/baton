import type { WorkspaceInvite } from "@baton/core";
import { Button, CopyButton, DataTable, TableBody, TableCell, TableHead, TableHeaderCell, TableRow } from "@baton/ui";
import { formatDateTimeShort, t } from "../i18n";
import { RoleBadge } from "./workspace-role";

export function PendingInvitesTable({ invites, createdUrls, onRevoke }: {
  invites: readonly WorkspaceInvite[];
  createdUrls: Readonly<Record<string, string>>;
  onRevoke: (invite: WorkspaceInvite) => void;
}) {
  const pendingInvites = invites.filter(invite => !invite.acceptedAt && !invite.revokedAt && !invite.declinedAt
    && Date.parse(invite.expiresAt) > Date.now() && (invite.maxUses === null || invite.useCount < invite.maxUses));
  if (pendingInvites.length === 0) return <p className="text-caption text-muted">{t("membersPendingInvitesEmpty")}</p>;
  return (
    <DataTable variant="flush">
      <TableHead>
        <TableHeaderCell>{t("inviteTargetLabel")}</TableHeaderCell>
        <TableHeaderCell>{t("memberColumnRole")}</TableHeaderCell>
        <TableHeaderCell>{t("inviteUsesColumn")}</TableHeaderCell>
        <TableHeaderCell>{t("invitePrefix")}</TableHeaderCell>
        <TableHeaderCell>{t("inviteExpiresAt")}</TableHeaderCell>
        <TableHeaderCell align="end">{t("memberColumnActions")}</TableHeaderCell>
      </TableHead>
      <TableBody>
        {pendingInvites.map(invite => {
          const targetLabel = invite.email || t("inviteGenericLink");
          const fullUrl = createdUrls[invite.id];
          return (
            <TableRow key={invite.id}>
              <TableHeaderCell scope="row" className="wrap-anywhere">
                <span className="font-medium text-ink">{targetLabel}</span>
              </TableHeaderCell>
              <TableCell><RoleBadge role={invite.role} /></TableCell>
              <TableCell className="whitespace-nowrap text-caption tabular-nums text-muted">
                {`${invite.useCount} / ${invite.maxUses ?? "∞"}`}
              </TableCell>
              <TableCell>
                <code className="text-caption text-muted">{invite.tokenPrefix}</code>
              </TableCell>
              <TableCell className="whitespace-nowrap text-caption tabular-nums text-muted">
                <time dateTime={invite.expiresAt}>{formatDateTimeShort(invite.expiresAt)}</time>
              </TableCell>
              <TableCell align="end">
                <div className="inline-flex flex-wrap items-center justify-end gap-1.5">
                  {fullUrl && (
                    <CopyButton
                      variant="secondary"
                      size="sm"
                      value={fullUrl}
                      copyLabel={t("inviteCopyLink")}
                      copiedLabel={t("inviteLinkCopied")}
                      failedLabel={t("inviteLinkCopyFailed")}
                    />
                  )}
                  <Button
                    variant="ghost"
                    size="sm"
                    aria-label={t("inviteRevokeNamed", { target: targetLabel })}
                    className="text-danger-ink! hover:bg-danger-surface!"
                    onClick={() => onRevoke(invite)}
                  >
                    {t("inviteRevoke")}
                  </Button>
                </div>
              </TableCell>
            </TableRow>
          );
        })}
      </TableBody>
    </DataTable>
  );
}
