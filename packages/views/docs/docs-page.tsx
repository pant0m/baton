"use client";
import {
  ApiError,
  canDeleteDocResource,
  clearDocDrafts,
  membersQueryOptions,
  paths,
  projectsQueryOptions,
  useCreateDocMutation,
  useCreatePrivateDocMutation,
  useDoc,
  useDocFolders,
  useDocs,
} from "@baton/core";
import { Button, Callout, EmptyState } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { lazy, Suspense, useCallback, useEffect, useState } from "react";
import { t, useLanguage } from "../i18n";
import { useAuth } from "../platform/auth-context";
import { useApi } from "../platform/api-context";
import { useNavigation } from "../platform/navigation";
import { useIsGuest, useWorkspace } from "../platform/workspace-guard";
import { useWorkspaceAgents } from "../shared/actor-options";
import { errorMessage } from "../shared/error-message";
import { LoadFeedback } from "../shared/load-feedback";
import type { DocSidebarDialogState } from "./doc-folder-dialogs";
import { DocNotFound } from "./doc-not-found";
import { purgeDocSession } from "./doc-session-registry";
import { purgeLive } from "../shared/live-tickets";
import { DocTreeSidebar } from "./doc-tree-sidebar";

const DocumentWorkspace = lazy(() => import("./document-workspace"));
const DocFolderDialogs = lazy(() => import("./doc-folder-dialogs"));

export function DocsPage({ selectedDocId }: { selectedDocId?: string }) {
  useLanguage();
  const api = useApi();
  const account = useAuth().me.user.id;
  const workspace = useWorkspace();
  const { push, search } = useNavigation();
  const createDoc = useCreateDocMutation(api, workspace.id);
  const createPrivateDoc = useCreatePrivateDocMutation(api, workspace.id);

  const [includeArchived, setIncludeArchived] = useState(false);
  const [localSelectedId, setLocalSelectedId] = useState<string | undefined>(selectedDocId);
  const [justCreatedDocId, setJustCreatedDocId] = useState<string | null>(null);
  const threadId = new URLSearchParams(search).get("thread");
  const [dialog, setDialog] = useState<DocSidebarDialogState | null>(null);

  useEffect(() => {
    if (selectedDocId !== undefined) {
      setLocalSelectedId(selectedDocId);
    }
  }, [selectedDocId]);

  const docsQuery = useDocs(api, workspace.id, {
    ...(includeArchived ? { includeArchived: true } : {}),
  });
  const allDocsQuery = useDocs(api, workspace.id, { includeArchived: true });
  const foldersQuery = useDocFolders(api, workspace.id);
  const membersQuery = useQuery(membersQueryOptions(api, workspace.id));
  // A guest's documents belong to one of their projects.
  const guest = useIsGuest();
  const guestProjects = useQuery({ ...projectsQueryOptions(api, workspace.id), enabled: guest });
  const agentsQuery = useWorkspaceAgents();

  const visibleDocs = docsQuery.data?.docs ?? [];
  const allDocs = allDocsQuery.data?.docs ?? visibleDocs;
  const archivedCount = allDocs.filter((doc) => Boolean(doc.archivedAt)).length;
  const folders = foldersQuery.data?.folders ?? [];
  const members = membersQuery.data?.members ?? [];
  const agents = agentsQuery.data?.agents ?? [];

  const effectiveDocId = selectedDocId ?? localSelectedId ?? visibleDocs[0]?.id;

  const detailQuery = useDoc(api, workspace.id, effectiveDocId ?? "", {
    enabled: Boolean(effectiveDocId),
  });
  const detailNotFound =
    detailQuery.error instanceof ApiError && [401, 403, 404].includes(detailQuery.error.status);

  // Guests cannot address agents, so they get the plain empty state.
  const firstRun = !guest && allDocsQuery.isSuccess && allDocs.length === 0 &&
    foldersQuery.isSuccess && folders.length === 0;
  const newDocButton = (
    <Button size="sm" loading={createDoc.isPending} onClick={() => handleCreateDoc()}>
      {t("docsNewDoc")}
    </Button>
  );

  function navigateToDoc(docId: string) {
    setLocalSelectedId(docId);
    push(paths.doc(workspace.slug, docId));
  }

  function handleCreateDoc(target?: { folderId?: string | null; parentId?: string | null }) {
    if (createDoc.isPending) return;
    createDoc.reset();
    const parentProject = target?.parentId ? allDocs.find(doc => doc.id === target.parentId)?.projectId : undefined;
    const guestProject = guest
      ? parentProject ?? guestProjects.data?.projects.find(project => !project.archivedAt)?.id ?? null
      : null;
    void createDoc.mutateAsync({
      title: t("docUntitled"),
      content: "",
      folderId: target?.parentId ? null : (target?.folderId ?? null),
      parentId: target?.parentId ?? null,
      projectId: guestProject,
    }).then(created => {
      setJustCreatedDocId(created.id);
      navigateToDoc(created.id);
    }).catch(() => undefined);
  }

  function handleCreatePrivateDoc() {
    if (createPrivateDoc.isPending || createDoc.isPending || guest) return;
    createPrivateDoc.reset();
    void createPrivateDoc.mutateAsync({
      title: t("docUntitled"),
      content: "",
    }).then(created => {
      setJustCreatedDocId(created.id);
      navigateToDoc(created.id);
    }).catch(() => undefined);
  }

  const clearAutoFocusTitle = useCallback(() => {
    setJustCreatedDocId(null);
  }, []);

  function handleDeletedDoc(deletedId: string) {
    const draftKey = [workspace.id, account, deletedId].join("/");
    purgeDocSession(draftKey);
    purgeLive(scope => scope.kind === "doc" && scope.id === deletedId);
    try {
      clearDocDrafts(localStorage, draftKey);
    } catch {
      // Storage may be unavailable; deletion has already succeeded on the server.
    }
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
        activeDocId={effectiveDocId}
        archivedCount={archivedCount}
        includeArchived={includeArchived}
        creatingDoc={createDoc.isPending || createPrivateDoc.isPending}
        canCreatePrivate={!guest}
        onCreatePrivateDoc={handleCreatePrivateDoc}
        onChangeIncludeArchived={setIncludeArchived}
        onSelectDoc={navigateToDoc}
        onCreateRootDoc={() => handleCreateDoc()}
        onCreateFolder={(parentId) => setDialog({ kind: "create-folder", parentId })}
        onCreateDocInFolder={(folderId) => handleCreateDoc({ folderId })}
        onRenameFolder={(folder) => setDialog({ kind: "rename-folder", folder })}
        onMoveFolder={(folder) => setDialog({ kind: "move-folder", folder })}
        onDeleteFolder={(folder) => setDialog({ kind: "delete-folder", folder })}
        onCreateSubdoc={(parentId) => handleCreateDoc({ parentId })}
        onRenameDoc={(doc) => setDialog({ kind: "rename-doc", doc })}
        onMoveDoc={(doc) => setDialog({ kind: "move-doc", doc })}
        onDeleteDoc={(doc) => setDialog({ kind: "delete-doc", doc })}
        canDeleteDoc={(doc) => canDeleteDocResource(doc, account, workspace.role, agents)}
        canDeleteFolder={(folder) => canDeleteDocResource(folder, account, workspace.role, agents)}
        canOrganize={!guest}
      />

      <div className="min-w-0">
        {(createDoc.isError || createPrivateDoc.isError) && (
          <div className="mb-3">
            <Callout tone="warning" role="alert">
              {errorMessage(createDoc.error ?? createPrivateDoc.error)}
            </Callout>
          </div>
        )}
        <LoadFeedback queries={[docsQuery]} />
        {!effectiveDocId ? (
          docsQuery.isSuccess && (firstRun ? (
            <section aria-label={t("docsIntroTitle")}>
              <EmptyState
                title={t("docsIntroTitle")}
                action={newDocButton}
                className="py-16"
              >
                <ul className="grid max-w-md gap-1.5 text-start text-caption text-muted">
                  {(["docsIntroAgents", "docsIntroDiscussions", "docsIntroHistory"] as const).map(key => (
                    <li key={key} className="list-disc ms-4">{t(key)}</li>
                  ))}
                </ul>
              </EmptyState>
            </section>
          ) : (
            <EmptyState
              title={t("docsEmptyTitle")}
              description={t("docsEmptyBody")}
              action={newDocButton}
              className="py-16"
            />
          ))
        ) : detailNotFound ? (
          <DocNotFound slug={workspace.slug} docId={effectiveDocId} />
        ) : !detailQuery.data ? (
          <LoadFeedback queries={[detailQuery]} />
        ) : (
          <Suspense fallback={<LoadFeedback queries={[detailQuery]} />}>
            <DocumentWorkspace
              key={[workspace.id, account, detailQuery.data.id].join("/")}
              doc={detailQuery.data}
              allDocs={allDocs}
              folders={folders}
              slug={workspace.slug}
              threadId={threadId}
              members={members}
              membersTruncated={membersQuery.data?.truncated}
              agents={agents}
              autoFocusTitle={justCreatedDocId === detailQuery.data.id}
              onTitleAutoFocused={clearAutoFocusTitle}
              onAccessCheck={() => void detailQuery.refetch()}
              onDeletedDoc={() => handleDeletedDoc(detailQuery.data.id)}
            />
          </Suspense>
        )}
      </div>

      {dialog && (
        <Suspense fallback={null}>
          <DocFolderDialogs
            dialog={dialog}
            folders={folders}
            allDocs={allDocs}
            onDeletedDoc={handleDeletedDoc}
            onClose={() => setDialog(current => current === dialog ? null : current)}
          />
        </Suspense>
      )}
    </div>
  );
}
