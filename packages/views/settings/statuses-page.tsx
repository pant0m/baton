"use client";

import { canAdministerWorkspace, statusesQueryOptions, workspaceCodeSettingsQueryOptions } from "@baton/core";
import { useQuery } from "@tanstack/react-query";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { LoadFeedback } from "../shared/load-feedback";
import { StatusLibraryPanel } from "./status-library-panel";

export function StatusesPage() {
  const api = useApi();
  const workspace = useWorkspace();
  const query = useQuery(statusesQueryOptions(api, workspace.id));
  const codeSettings = useQuery({ ...workspaceCodeSettingsQueryOptions(api, workspace.id), enabled: true, retry: false });
  const canWrite = canAdministerWorkspace(workspace.role);

  return (
    <section className="grid gap-6">
      <header className="grid gap-1.5">
        <h1 className="text-title font-semibold tracking-tight">{t("statuses")}</h1>
        <p className="text-[13.5px] text-muted">{t("statusesIntro")}</p>
      </header>
      <LoadFeedback queries={[query]} />
      <StatusLibraryPanel
        statuses={query.data?.statuses}
        canWrite={canWrite}
        onPrMergedStatusKey={codeSettings.data?.onPrMergedStatusKey}
      />
    </section>
  );
}
