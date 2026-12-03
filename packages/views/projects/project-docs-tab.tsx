"use client";

import { docsQueryOptions, paths, useCreateDocMutation } from "@baton/core";
import { Badge, Button, Callout, DataTable, TableBody, TableCell, TableHead, TableHeaderCell, TableRow } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { formatRelativeTime, t } from "../i18n";
import { useApi } from "../platform/api-context";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";
import { LoadFeedback } from "../shared/load-feedback";

export function ProjectDocsTab({ projectId }: { projectId: string }) {
  const api = useApi();
  const workspace = useWorkspace();
  const { push } = useNavigation();
  const docsQuery = useQuery(docsQueryOptions(api, workspace.id, { projectId }));
  const createDoc = useCreateDocMutation(api, workspace.id);
  const [createError, setCreateError] = useState<string>();

  const docs = (docsQuery.data?.docs ?? []).filter(doc => doc.projectId === projectId);

  async function handleCreateDoc() {
    setCreateError(undefined);
    try {
      const created = await createDoc.mutateAsync({
        title: t("projectDocsUntitled"),
        projectId,
        content: "",
      });
      push(paths.doc(workspace.slug, created.id));
    } catch (cause) {
      setCreateError(errorMessage(cause));
    }
  }

  return (
    <div data-project-docs-tab="" className="grid min-w-0 gap-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 className="text-heading font-semibold text-ink">{t("projectTabDocs")}</h2>
        <Button size="sm" loading={createDoc.isPending} onClick={() => { void handleCreateDoc(); }}>
          + {t("projectDocsCreate")}
        </Button>
      </div>
      <LoadFeedback queries={[docsQuery]} />
      {createError && <Callout tone="warning" role="alert">{createError}</Callout>}
      {docsQuery.isSuccess && docs.length === 0 ? (
        <p className="rounded-panel border border-dashed border-divider px-4 py-8 text-center text-control text-muted">
          {t("projectDocsEmpty")}
        </p>
      ) : docs.length > 0 ? (
        <DataTable>
          <TableHead>
            <TableHeaderCell>{t("viewsColName")}</TableHeaderCell>
            <TableHeaderCell>{t("issueTableColUpdatedAt")}</TableHeaderCell>
          </TableHead>
          <TableBody>
            {docs.map(doc => (
              <TableRow key={doc.id}>
                <TableHeaderCell scope="row" className="wrap-anywhere">
                  <div className="flex items-center gap-2">
                    <NavigationLink variant="title" href={paths.doc(workspace.slug, doc.id)}>
                      {doc.title || t("projectDocsUntitled")}
                    </NavigationLink>
                    {doc.archivedAt && <Badge tone="neutral">{t("agentArchived")}</Badge>}
                  </div>
                </TableHeaderCell>
                <TableCell className="whitespace-nowrap text-caption text-muted">
                  {formatRelativeTime(doc.updatedAt)}
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </DataTable>
      ) : null}
    </div>
  );
}
