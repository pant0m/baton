"use client";
import {
  ApiError,
  membersQueryOptions,
  paths,
  projectsQueryOptions,
  useDoc,
  useDocFolders,
  useDocs,
} from "@baton/core";
import { EmptyState } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { lazy, Suspense, useEffect, useState } from "react";
import { t } from "../i18n";
import { useAuth } from "../platform/auth-context";
import { useApi } from "../platform/api-context";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { useWorkspaceAgents } from "../shared/actor-options";
import { LoadFeedback } from "../shared/load-feedback";
import type { DocSidebarDialogState } from "./doc-folder-dialogs";
import { DocOutlineToggle } from "./doc-outline-toggle";
import { DocTreeSidebar } from "./doc-tree-sidebar";

const DocumentWorkspace = lazy(() => import("./document-workspace"));
const DocFolderDialogs = lazy(() => import("./doc-folder-dialogs"));

export function DocsPage({ selectedDocId }: { selectedDocId?: string }) {
  const api = useApi();
  const account = useAuth().me.user.id;
  const workspace = useWorkspace();
  const { push, search } = useNavigation();

  const [projectFilter, setProjectFilter] = useState("");
  const [includeArchived, setIncludeArchived] = useState(false);
  const [localSelectedId, setLocalSelectedId] = useState<string | undefined>(selectedDocId);
  const threadId = new URLSearchParams(search).get("thread");
  const [dialog, setDialog] = useState<DocSidebarDialogState | null>(null);

  useEffect(() => {
    if (selectedDocId !== undefined) {
      setLocalSelectedId(selectedDocId);
    }
  }, [selectedDocId]);

  const docsQuery = useDocs(api, workspace.id, {
    ...(projectFilter ? { projectId: projectFilter } : {}),
    ...(includeArchived ? { includeArchived: true } : {}),
  });
  const allDocsQuery = useDocs(api, workspace.id, { includeArchived: true });
  const foldersQuery = useDocFolders(api, workspace.id);
  const projectsQuery = useQuery(projectsQueryOptions(api, workspace.id));
  const membersQuery = useQuery(membersQueryOptions(api, workspace.id));
  const agentsQuery = useWorkspaceAgents();

  const visibleDocs = docsQuery.data?.docs ?? [];
  const allDocs = allDocsQuery.data?.docs ?? visibleDocs;
  const folders = foldersQuery.data?.folders ?? [];
  const projects = projectsQuery.data?.projects ?? [];
  const members = membersQuery.data?.members ?? [];
  const agents = agentsQuery.data?.agents ?? [];

  const effectiveDocId = selectedDocId ?? localSelectedId ?? visibleDocs[0]?.id;

  const detailQuery = useDoc(api, workspace.id, effectiveDocId ?? "", {
    enabled: Boolean(effectiveDocId),
  });
  const detailNotFound =
    detailQuery.error instanceof ApiError && [401, 403, 404].includes(detailQuery.error.status);

  function navigateToDoc(docId: string) {
    setLocalSelectedId(docId);
    push(paths.doc(workspace.slug, docId));
  }

  function handleDeletedDoc(deletedId: string) {
    if (deletedId === effectiveDocId) {
      setLocalSelectedId(undefined);
      push(paths.docs(workspace.slug));
    }
  }

  return (
    <div className="mx-auto grid max-w-[92rem] gap-4 lg:min-h-[calc(100dvh-5.5rem)] lg:grid-cols-[15.5rem_minmax(0,1fr)]">
      <DocTreeSidebar
        workspaceId={workspace.id}
        slug={workspace.slug}
        folders={folders}
        docs={visibleDocs}
        projects={projects}
        activeDocId={effectiveDocId}
        projectFilter={projectFilter}
        includeArchived={includeArchived}
        onChangeProjectFilter={setProjectFilter}
        onChangeIncludeArchived={setIncludeArchived}
        onSelectDoc={navigateToDoc}
        onCreateRootDoc={() => setDialog({ kind: "create-doc" })}
        onCreateFolder={(parentId) => setDialog({ kind: "create-folder", parentId })}
        onCreateDocInFolder={(folderId) => setDialog({ kind: "create-doc", folderId })}
        onRenameFolder={(folder) => setDialog({ kind: "rename-folder", folder })}
        onMoveFolder={(folder) => setDialog({ kind: "move-folder", folder })}
        onDeleteFolder={(folder) => setDialog({ kind: "delete-folder", folder })}
        onCreateSubdoc={(parentId) => setDialog({ kind: "create-doc", parentId })}
        onRenameDoc={(doc) => setDialog({ kind: "rename-doc", doc })}
        onMoveDoc={(doc) => setDialog({ kind: "move-doc", doc })}
        onDeleteDoc={(doc) => setDialog({ kind: "delete-doc", doc })}
      />

      <div className="min-w-0">
        <LoadFeedback queries={[docsQuery]} />
        {!effectiveDocId ? (
          docsQuery.isSuccess && (
            <EmptyState
              title={t("docsEmptyTitle")}
              description={t("docsEmptyBody")}
              className="py-16"
            />
          )
        ) : detailNotFound ? (
          <div className="grid justify-items-start gap-3 rounded-panel border border-divider bg-surface p-6">
            <h1 className="text-title font-semibold tracking-tight">{t("docsNotFound")}</h1>
            <NavigationLink href={paths.docs(workspace.slug)}>{t("docsBackToIndex")}</NavigationLink>
          </div>
        ) : !detailQuery.data ? (
          <LoadFeedback queries={[detailQuery]} />
        ) : (
          <>
            <DocOutlineToggle
              docId={detailQuery.data.id}
              content={detailQuery.data.content}
            />
            <Suspense fallback={<LoadFeedback queries={[detailQuery]} />}>
              <DocumentWorkspace
                key={[workspace.id, account, detailQuery.data.id].join("/")}
                doc={detailQuery.data}
                allDocs={allDocs}
                slug={workspace.slug}
                threadId={threadId}
                members={members}
                membersTruncated={membersQuery.data?.truncated}
                agents={agents}
                onAccessCheck={() => void detailQuery.refetch()}
                onDeletedDoc={() => handleDeletedDoc(detailQuery.data.id)}
              />
            </Suspense>
          </>
        )}
      </div>

      {dialog && (
        <Suspense fallback={null}>
          <DocFolderDialogs
            dialog={dialog}
            folders={folders}
            allDocs={allDocs}
            projects={projects}
            defaultProjectId={projectFilter || null}
            onCreatedDoc={(created) => {
              setDialog(null);
              navigateToDoc(created.id);
            }}
            onDeletedDoc={handleDeletedDoc}
            onClose={() => setDialog(null)}
          />
        </Suspense>
      )}
    </div>
  );
}
