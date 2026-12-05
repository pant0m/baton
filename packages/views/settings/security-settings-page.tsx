"use client";

import { canAdministerWorkspace } from "@baton/core";
import { Badge, Button, Callout, ConfirmDialog } from "@baton/ui";
import { useMutation, useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { formatDateTimeShort, t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";
import { LoadFeedback } from "../shared/load-feedback";
import { SettingsCard } from "./settings-controls";

export interface WorkspaceEncryptionStatus {
  activeKeyVersion: number | null;
  activeKeyCreatedAt?: string | null;
  lastRotatedAt?: string | null;
  retiredKeyCount: number;
  encryptedSecretCount: number;
  active_key_version?: number | null;
  active_key_created_at?: string | null;
  last_rotated_at?: string | null;
  retired_key_count?: number;
  encrypted_secret_count?: number;
}

export interface RotateWorkspaceDekResult {
  activeKeyVersion: number;
  reencryptedCount: number;
  rotatedAt?: string | null;
  active_key_version?: number;
  reencrypted_count?: number;
}

interface Phase5SecurityApi {
  getEncryptionStatus(scope?: { workspaceId?: string; signal?: AbortSignal }): Promise<WorkspaceEncryptionStatus>;
  rotateWorkspaceDek(scope?: { workspaceId?: string }): Promise<RotateWorkspaceDekResult>;
}

function normalizeStatus(raw: WorkspaceEncryptionStatus) {
  return {
    activeKeyVersion: raw.activeKeyVersion ?? raw.active_key_version ?? null,
    activeKeyCreatedAt: raw.activeKeyCreatedAt ?? raw.active_key_created_at ?? null,
    lastRotatedAt: raw.lastRotatedAt ?? raw.last_rotated_at ?? null,
    retiredKeyCount: raw.retiredKeyCount ?? raw.retired_key_count ?? 0,
    encryptedSecretCount: raw.encryptedSecretCount ?? raw.encrypted_secret_count ?? 0,
  };
}

function normalizeRotateResult(raw: RotateWorkspaceDekResult) {
  return {
    activeKeyVersion: raw.activeKeyVersion ?? raw.active_key_version ?? 1,
    reencryptedCount: raw.reencryptedCount ?? raw.reencrypted_count ?? 0,
  };
}

export function SecuritySettingsPage() {
  const api = useApi();
  const securityApi = api as unknown as Phase5SecurityApi;
  const workspace = useWorkspace();
  const isMember = !canAdministerWorkspace(workspace.role);
  const isOwner = workspace.role === "owner";

  const [confirmOpen, setConfirmOpen] = useState(false);
  const [rotatedResult, setRotatedResult] = useState<{ activeKeyVersion: number; reencryptedCount: number }>();

  const encryptionQuery = useQuery({
    queryKey: ["workspace", workspace.id, "security", "encryption"],
    queryFn: ({ signal }) => securityApi.getEncryptionStatus({ workspaceId: workspace.id, signal }),
    enabled: !isMember,
  });

  const rotateDek = useMutation({
    mutationFn: () => securityApi.rotateWorkspaceDek({ workspaceId: workspace.id }),
    onSuccess: async raw => {
      const normalized = normalizeRotateResult(raw);
      setRotatedResult(normalized);
      setConfirmOpen(false);
      await encryptionQuery.refetch();
    },
  });

  const status = encryptionQuery.data ? normalizeStatus(encryptionQuery.data) : undefined;

  return (
    <section className="grid gap-6">
      <header className="grid gap-1">
        <h1 className="text-title font-semibold tracking-tight">{t("settingsSecurity")}</h1>
        <p className="text-[13.5px] text-muted">{t("securitySettingsIntro")}</p>
      </header>

      {isMember ? (
        <Callout tone="info">{t("securityMemberReadOnlyCallout")}</Callout>
      ) : (
        <>
          <LoadFeedback queries={[encryptionQuery]} />

          {rotatedResult && (
            <Callout tone="success" role="status">
              {t("securityRotateSuccessBanner", {
                version: rotatedResult.activeKeyVersion,
                count: rotatedResult.reencryptedCount,
              })}
            </Callout>
          )}

          {status && (
            <SettingsCard
              title={t("securityEnvelopeCardTitle")}
              description={t("securityEnvelopeCardDesc")}
              footer={(
                <div className="flex w-full flex-wrap items-center justify-between gap-3">
                  <span className="text-caption text-muted">
                    {!isOwner ? t("securityRotateOwnerOnlyHint") : ""}
                  </span>
                  <Button
                    disabled={!isOwner || rotateDek.isPending}
                    onClick={() => {
                      rotateDek.reset();
                      setConfirmOpen(true);
                    }}
                  >
                    {t("securityRotateDekAction")}
                  </Button>
                </div>
              )}
            >
              <dl className="grid gap-4 sm:grid-cols-2">
                <div className="grid gap-1 rounded-control border border-divider bg-surface-subtle/40 p-3.5">
                  <dt className="text-caption text-muted">{t("securityActiveDekLabel")}</dt>
                  <dd className="font-semibold tabular-nums text-ink">
                    {status.activeKeyVersion !== null && status.activeKeyVersion > 0 ? (
                      <Badge tone="info">{t("securityDekVersionValue", { version: status.activeKeyVersion })}</Badge>
                    ) : (
                      <Badge tone="neutral">{t("securityDekNotInitialized")}</Badge>
                    )}
                  </dd>
                </div>

                <div className="grid gap-1 rounded-control border border-divider bg-surface-subtle/40 p-3.5">
                  <dt className="text-caption text-muted">{t("securityLogRedactionLabel")}</dt>
                  <dd>
                    <Badge tone="success">{t("securityLogRedactionActive")}</Badge>
                  </dd>
                </div>

                <div className="grid gap-1 rounded-control border border-divider bg-surface-subtle/40 p-3.5">
                  <dt className="text-caption text-muted">{t("securityEncryptedSecretsLabel")}</dt>
                  <dd className="text-heading font-semibold tabular-nums text-ink">{status.encryptedSecretCount}</dd>
                </div>

                <div className="grid gap-1 rounded-control border border-divider bg-surface-subtle/40 p-3.5">
                  <dt className="text-caption text-muted">{t("securityRetiredKeysLabel")}</dt>
                  <dd className="text-heading font-semibold tabular-nums text-ink">{status.retiredKeyCount}</dd>
                </div>

                <div className="grid gap-1 rounded-control border border-divider bg-surface-subtle/40 p-3.5 sm:col-span-2">
                  <dt className="text-caption text-muted">{t("securityLastRotatedLabel")}</dt>
                  <dd className="text-caption tabular-nums text-ink">
                    {status.lastRotatedAt ? (
                      <time dateTime={status.lastRotatedAt}>{formatDateTimeShort(status.lastRotatedAt)}</time>
                    ) : (
                      <span className="text-muted">{t("securityNeverRotated")}</span>
                    )}
                  </dd>
                </div>
              </dl>
            </SettingsCard>
          )}

          {confirmOpen && isOwner && (
            <ConfirmDialog
              title={t("securityRotateConfirmTitle")}
              confirmLabel={t("securityRotateConfirmSubmit")}
              cancelLabel={t("cancel")}
              pending={rotateDek.isPending}
              error={rotateDek.isError ? errorMessage(rotateDek.error) : undefined}
              onClose={() => {
                rotateDek.reset();
                setConfirmOpen(false);
              }}
              onConfirm={() => {
                rotateDek.mutate();
              }}
            >
              <p className="text-muted">{t("securityRotateConfirmBody")}</p>
            </ConfirmDialog>
          )}
        </>
      )}
    </section>
  );
}
