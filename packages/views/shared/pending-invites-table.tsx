import {
  useCreateWorkspaceInviteMutation, useRevokeWorkspaceInviteMutation, workspaceInvitesQueryOptions,
  type CreateWorkspaceInviteResponse, type WorkspaceInvite,
} from "@baton/core";
import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { Badge, Button, ConfirmDialog, CopyButton, DataTable, TableBody, TableCell, TableHead, TableHeaderCell, TableRow } from "@baton/ui";
import { formatDateTimeShort, t, type MessageKey } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "./error-message";
import { RoleBadge } from "./workspace-role";

function resolvedOutcome(invite: WorkspaceInvite, now: number): { label: MessageKey; at: string | null } | undefined {
  if (invite.declinedAt) return { label: "inviteStatusDeclined", at: invite.declinedAt };
  const full = invite.maxUses !== null && invite.useCount >= invite.maxUses;
  if (invite.acceptedAt || full) {
    return { label: full && !invite.email ? "inviteStatusExhausted" : "inviteStatusAccepted", at: invite.acceptedAt };
  }
  if (invite.revokedAt) return { label: "inviteStatusRevoked", at: invite.revokedAt };
  if (Date.parse(invite.expiresAt) <= now) return { label: "inviteStatusExpired", at: invite.expiresAt };
}

function inviteUses(invite: WorkspaceInvite) {
  return `${invite.useCount} / ${invite.maxUses ?? "∞"}`;
}

export function PendingInvitesTable({ invites, createdUrls, onRevoke, onCreated }: {
  invites: readonly WorkspaceInvite[];
  createdUrls: Readonly<Record<string, string>>;
  onRevoke: (invite: WorkspaceInvite) => void;
  onCreated: (created: CreateWorkspaceInviteResponse) => void;
}) {
  const [replacing, setReplacing] = useState<WorkspaceInvite>();
  const now = Date.now();
  const pendingInvites: WorkspaceInvite[] = [];
  const resolvedInvites = [];
  for (const invite of invites) {
    const outcome = resolvedOutcome(invite, now);
    if (outcome) resolvedInvites.push({ invite, ...outcome });
    else pendingInvites.push(invite);
  }
  return <div className="grid gap-3">
    {pendingInvites.length === 0 ? <p className="text-caption text-muted">{t("membersPendingInvitesEmpty")}</p> : (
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
                  {inviteUses(invite)}
                </TableCell>
                <TableCell>
                  <code className="text-caption text-muted">{invite.tokenPrefix}</code>
                </TableCell>
                <TableCell className="whitespace-nowrap text-caption tabular-nums text-muted">
                  <time dateTime={invite.expiresAt}>{formatDateTimeShort(invite.expiresAt)}</time>
                </TableCell>
                <TableCell align="end">
                  <div className="inline-flex flex-wrap items-center justify-end gap-1.5">
                    {fullUrl ? (
                      <CopyButton
                        variant="secondary"
                        size="sm"
                        value={fullUrl}
                        copyLabel={t("inviteCopyLink")}
                        copiedLabel={t("inviteLinkCopied")}
                        failedLabel={t("inviteLinkCopyFailed")}
                      />
                    ) : invite.role !== "owner" && (
                      <Button variant="secondary" size="sm" onClick={() => setReplacing(invite)}>{t("inviteReplaceLink")}</Button>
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
    )}
    {resolvedInvites.length > 0 && (
      <details className="border-t border-divider pt-3">
        <summary className="cursor-pointer text-caption font-medium tabular-nums text-muted">{t("inviteResolvedCount", { count: resolvedInvites.length })}</summary>
        <DataTable variant="flush">
          <TableHead>
            <TableHeaderCell>{t("inviteTargetLabel")}</TableHeaderCell>
            <TableHeaderCell>{t("memberColumnRole")}</TableHeaderCell>
            <TableHeaderCell>{t("inviteUsesColumn")}</TableHeaderCell>
            <TableHeaderCell>{t("inviteStatusColumn")}</TableHeaderCell>
            <TableHeaderCell>{t("inviteResolvedAt")}</TableHeaderCell>
          </TableHead>
          <TableBody>
            {resolvedInvites.map(({ invite, label, at }) => (
              <TableRow key={invite.id}>
                <TableHeaderCell scope="row" className="wrap-anywhere">
                  {invite.email || <>{t("inviteGenericLink")} <code className="text-caption text-muted">{invite.tokenPrefix}</code></>}
                </TableHeaderCell>
                <TableCell><RoleBadge role={invite.role} /></TableCell>
                <TableCell className="whitespace-nowrap text-caption tabular-nums">{inviteUses(invite)}</TableCell>
                <TableCell><Badge tone="neutral">{t(label)}</Badge></TableCell>
                <TableCell className="whitespace-nowrap text-caption tabular-nums text-muted">
                  {at ? <time dateTime={at}>{formatDateTimeShort(at)}</time> : "—"}
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </DataTable>
      </details>
    )}
    {replacing && <ReplaceInviteDialog invite={replacing} onCreated={onCreated} onClose={() => setReplacing(undefined)} />}
  </div>;
}

function ReplaceInviteDialog({ invite, onCreated, onClose }: {
  invite: WorkspaceInvite;
  onCreated: (created: CreateWorkspaceInviteResponse) => void;
  onClose: () => void;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const client = useQueryClient();
  const revoke = useRevokeWorkspaceInviteMutation(api, workspace.id);
  const create = useCreateWorkspaceInviteMutation(api, workspace.id);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<string>();

  async function replace() {
    if (pending || invite.role === "owner") return;
    setPending(true);
    setError(undefined);
    try {
      if (!revoke.isSuccess) await revoke.mutateAsync(invite.id);
      // Uses may change while the confirmation is open. Revocation freezes the final quota.
      const options = workspaceInvitesQueryOptions(api, workspace.id);
      const latest = await client.fetchQuery({ ...options, staleTime: Infinity });
      const revoked = latest.invites.find(row => row.id === invite.id && row.revokedAt);
      if (!revoked) throw new Error("Revoked invitation unavailable");
      const result = await create.mutateAsync({
        email: invite.email, role: invite.role, projectIds: invite.projectIds,
        maxUses: revoked.maxUses === null ? 0 : Math.max(1, revoked.maxUses - revoked.useCount),
      });
      onCreated(result);
      onClose();
    } catch (cause) {
      setError(errorMessage(cause));
    } finally {
      setPending(false);
    }
  }

  return <ConfirmDialog title={t("inviteReplaceLink")} cancelLabel={t("cancel")} pending={pending}
    error={error} onConfirm={() => { void replace(); }} onClose={onClose}>
    <p className="wrap-anywhere text-muted">
      {t(revoke.isSuccess && error ? "inviteReplaceRevoked" : "inviteReplaceWarning", { prefix: invite.tokenPrefix })}
    </p>
    {(invite.useCount > 0 || invite.maxUses !== 1) && (
      <p className="text-caption tabular-nums text-muted">{t("inviteReplaceUses", { uses: inviteUses(invite) })}</p>
    )}
  </ConfirmDialog>;
}
