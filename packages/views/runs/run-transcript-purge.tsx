"use client";

import { usePurgeRunTranscriptMutation, type RunStatus } from "@baton/core";
import { Button, Callout, ConfirmDialog } from "@baton/ui";
import { useState } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";

export function RunTranscriptPurgedNotice({ purgedAt }: { purgedAt: string | null | undefined }) {
  if (!purgedAt) return null;
  return <Callout role="status">{t("runTranscriptPurgedNotice")}</Callout>;
}

function isFinished(status: RunStatus) {
  return status === "completed" || status === "failed" || status === "cancelled";
}

/** Owners and admins delete the event log of a finished run; the server keeps its status, timing and usage. */
export function RunPurgeTranscriptButton({ runId, chatId, status, purgedAt }: {
  runId: string;
  chatId?: string | null;
  status: RunStatus;
  purgedAt: string | null | undefined;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const purge = usePurgeRunTranscriptMutation(api, workspace.id);
  const [confirming, setConfirming] = useState(false);
  const canPurge = workspace.role === "owner" || workspace.role === "admin";
  if (!canPurge || purgedAt || !isFinished(status)) return null;

  function close() {
    if (purge.isPending) return;
    setConfirming(false);
    purge.reset();
  }

  return <>
    <Button variant="danger" size="sm" onClick={() => setConfirming(true)}>{t("runPurgeTranscript")}</Button>
    {confirming && (
      <ConfirmDialog title={t("runPurgeTranscript")} cancelLabel={t("cancel")} pending={purge.isPending}
        error={purge.isError ? errorMessage(purge.error) : undefined}
        onConfirm={() => {
          void purge.mutateAsync({ runId, chatId }).then(() => setConfirming(false), () => undefined);
        }}
        onClose={close}>
        <p className="text-muted">{t("runPurgeTranscriptConfirm")}</p>
      </ConfirmDialog>
    )}
  </>;
}
