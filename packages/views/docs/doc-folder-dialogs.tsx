"use client";

import {
  collectDescendantDocIds,
  collectDescendantFolderIds,
  useCreateDocFolderMutation,
  useCreateDocMutation,
  useDeleteDocFolderMutation,
  useDeleteDocMutation,
  useMoveDocFolderMutation,
  useMoveDocMutation,
  useUpdateDocFolderMutation,
  useUpdateDocMutation,
  type DocDetail,
  type DocFolder,
  type DocSummary,
  type ProjectListItem,
} from "@baton/core";
import {
  Button,
  Callout,
  ConfirmDialog,
  Dialog,
  Field,
  Input,
  Select,
  Textarea,
} from "@baton/ui";
import { useMemo, useState, type FormEvent } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";

export type DocSidebarDialogState =
  | { kind: "create-doc"; folderId?: string | null; parentId?: string | null }
  | { kind: "rename-doc"; doc: DocSummary }
  | { kind: "move-doc"; doc: DocSummary }
  | { kind: "delete-doc"; doc: DocSummary }
  | { kind: "create-folder"; parentId?: string | null }
  | { kind: "rename-folder"; folder: DocFolder }
  | { kind: "move-folder"; folder: DocFolder }
  | { kind: "delete-folder"; folder: DocFolder };

function CreateDocModal({
  docs,
  folders,
  projects,
  defaultFolderId,
  defaultParentId,
  defaultProjectId,
  onCreated,
  onClose,
}: {
  docs: readonly DocSummary[];
  folders: readonly DocFolder[];
  projects: readonly ProjectListItem[];
  defaultFolderId?: string | null;
  defaultParentId?: string | null;
  defaultProjectId?: string | null;
  onCreated: (doc: DocDetail) => void;
  onClose: () => void;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const createDoc = useCreateDocMutation(api, workspace.id);

  const [title, setTitle] = useState("");
  const [icon, setIcon] = useState("");
  const [folderId, setFolderId] = useState(defaultParentId ? "" : (defaultFolderId ?? ""));
  const [parentId, setParentId] = useState(defaultParentId ?? "");
  const [projectId, setProjectId] = useState(defaultProjectId ?? "");
  const [content, setContent] = useState("");
  const [titleError, setTitleError] = useState<string>();

  function handleSubmit(event: FormEvent) {
    event.preventDefault();
    const trimmed = title.trim();
    if (!trimmed) {
      setTitleError(t("docTitleRequired"));
      return;
    }
    setTitleError(undefined);
    createDoc.reset();
    createDoc.mutate(
      {
        title: trimmed,
        content,
        ...(icon.trim() ? { icon: icon.trim() } : {}),
        parentId: parentId || null,
        folderId: parentId ? null : (folderId || null),
        projectId: projectId || null,
      },
      { onSuccess: onCreated },
    );
  }

  return (
    <Dialog title={t("docCreateDialogTitle")} onClose={onClose} size="lg">
      <form className="grid gap-3.5" onSubmit={handleSubmit} noValidate>
        {createDoc.isError && (
          <Callout tone="warning" role="alert">
            {errorMessage(createDoc.error)}
          </Callout>
        )}

        <div className="grid gap-3 sm:grid-cols-[minmax(0,1fr)_9rem]">
          <Field label={t("docTitleLabel")} error={titleError}>
            {(props) => (
              <Input
                {...props}
                autoFocus
                value={title}
                placeholder={t("docTitlePlaceholder")}
                onChange={(event) => {
                  setTitle(event.currentTarget.value);
                  if (titleError) setTitleError(undefined);
                }}
              />
            )}
          </Field>

          <Field label={t("docIconLabel")}>
            {(props) => (
              <Input
                {...props}
                value={icon}
                placeholder={t("docIconPlaceholder")}
                onChange={(event) => setIcon(event.currentTarget.value)}
              />
            )}
          </Field>
        </div>

        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={t("docsFolderParentLabel")}>
            {(props) => (
              <Select
                {...props}
                value={folderId}
                onChange={(event) => {
                  const next = event.currentTarget.value;
                  setFolderId(next);
                  if (next) setParentId("");
                }}
              >
                <option value="">{t("docsFolderRootOption")}</option>
                {folders.map((folder) => (
                  <option key={folder.id} value={folder.id}>
                    {folder.name}
                  </option>
                ))}
              </Select>
            )}
          </Field>

          <Field label={t("docMoveParentLabel")}>
            {(props) => (
              <Select
                {...props}
                value={parentId}
                onChange={(event) => {
                  const next = event.currentTarget.value;
                  setParentId(next);
                  if (next) setFolderId("");
                }}
              >
                <option value="">{t("docMoveRootOption")}</option>
                {docs.filter((doc) => !doc.archivedAt).map((doc) => (
                  <option key={doc.id} value={doc.id}>
                    {doc.title}
                  </option>
                ))}
              </Select>
            )}
          </Field>
        </div>

        <Field label={t("docProjectLabel")}>
          {(props) => (
            <Select
              {...props}
              value={projectId}
              onChange={(event) => setProjectId(event.currentTarget.value)}
            >
              <option value="">{t("docProjectNone")}</option>
              {projects.map((project) => (
                <option key={project.id} value={project.id}>
                  {project.name}
                </option>
              ))}
            </Select>
          )}
        </Field>

        <Field label={t("docContentLabel")}>
          {(props) => (
            <Textarea
              {...props}
              rows={7}
              value={content}
              placeholder={t("docContentPlaceholder")}
              onChange={(event) => setContent(event.currentTarget.value)}
            />
          )}
        </Field>

        <div className="flex justify-end gap-2 pt-1">
          <Button type="button" variant="ghost" onClick={onClose}>
            {t("cancel")}
          </Button>
          <Button type="submit" loading={createDoc.isPending}>
            {t("docCreateSubmit")}
          </Button>
        </div>
      </form>
    </Dialog>
  );
}

function RenameDocModal({
  doc,
  onClose,
}: {
  doc: DocSummary;
  onClose: () => void;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const updateDoc = useUpdateDocMutation(api, workspace.id);
  const [title, setTitle] = useState(doc.title);
  const [titleError, setTitleError] = useState<string>();

  function handleSubmit(event: FormEvent) {
    event.preventDefault();
    const trimmed = title.trim();
    if (!trimmed) {
      setTitleError(t("docTitleRequired"));
      return;
    }
    setTitleError(undefined);
    updateDoc.reset();
    updateDoc.mutate(
      {
        id: doc.id,
        input: {
          expectedRevision: doc.revision,
          title: trimmed,
        },
      },
      { onSuccess: () => onClose() },
    );
  }

  return (
    <Dialog title={t("docsDocRenameDialogTitle")} onClose={onClose} size="md">
      <form className="grid gap-3.5" onSubmit={handleSubmit} noValidate>
        {updateDoc.isError && (
          <Callout tone="warning" role="alert">
            {errorMessage(updateDoc.error)}
          </Callout>
        )}
        <Field label={t("docTitleLabel")} error={titleError}>
          {(props) => (
            <Input
              {...props}
              autoFocus
              value={title}
              placeholder={t("docTitlePlaceholder")}
              onChange={(event) => {
                setTitle(event.currentTarget.value);
                if (titleError) setTitleError(undefined);
              }}
            />
          )}
        </Field>
        <div className="flex justify-end gap-2">
          <Button type="button" variant="ghost" onClick={onClose}>
            {t("cancel")}
          </Button>
          <Button type="submit" loading={updateDoc.isPending}>
            {t("docsDocRenameSubmit")}
          </Button>
        </div>
      </form>
    </Dialog>
  );
}

function MoveDocAnywhereModal({
  doc,
  folders,
  allDocs,
  onClose,
}: {
  doc: DocSummary;
  folders: readonly DocFolder[];
  allDocs: readonly DocSummary[];
  onClose: () => void;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const moveDoc = useMoveDocMutation(api, workspace.id);

  const initialTarget = doc.parentId
    ? `doc:${doc.parentId}`
    : doc.folderId
      ? `folder:${doc.folderId}`
      : "root";
  const [target, setTarget] = useState(initialTarget);

  const blockedDocIds = useMemo(
    () => collectDescendantDocIds(allDocs, doc.id),
    [allDocs, doc.id],
  );
  const docCandidates = useMemo(
    () => allDocs.filter((item) => !item.archivedAt && !blockedDocIds.has(item.id)),
    [allDocs, blockedDocIds],
  );

  function handleSubmit(event: FormEvent) {
    event.preventDefault();
    moveDoc.reset();
    let input: { parentId: string | null; folderId: string | null };
    if (target.startsWith("folder:")) {
      input = { parentId: null, folderId: target.slice("folder:".length) };
    } else if (target.startsWith("doc:")) {
      input = { parentId: target.slice("doc:".length), folderId: null };
    } else {
      input = { parentId: null, folderId: null };
    }
    moveDoc.mutate({ id: doc.id, input }, { onSuccess: () => onClose() });
  }

  return (
    <Dialog title={t("docMoveDialogTitle")} onClose={onClose} size="md">
      <form className="grid gap-3.5" onSubmit={handleSubmit}>
        {moveDoc.isError && (
          <Callout tone="warning" role="alert">
            {errorMessage(moveDoc.error)}
          </Callout>
        )}
        <Field label={t("docsDocMoveDestinationLabel")} hint={t("docMoveCycleHint")}>
          {(props) => (
            <Select
              {...props}
              value={target}
              onChange={(event) => setTarget(event.currentTarget.value)}
            >
              <option value="root">{t("docsFolderRootOption")}</option>
              {folders.length > 0 && (
                <optgroup label={t("docsDocMoveFoldersGroup")}>
                  {folders.map((folder) => (
                    <option key={folder.id} value={`folder:${folder.id}`}>
                      {folder.name}
                    </option>
                  ))}
                </optgroup>
              )}
              {docCandidates.length > 0 && (
                <optgroup label={t("docsDocMoveDocsGroup")}>
                  {docCandidates.map((candidate) => (
                    <option key={candidate.id} value={`doc:${candidate.id}`}>
                      {candidate.title}
                    </option>
                  ))}
                </optgroup>
              )}
            </Select>
          )}
        </Field>
        <div className="flex justify-end gap-2">
          <Button type="button" variant="ghost" onClick={onClose}>
            {t("cancel")}
          </Button>
          <Button type="submit" loading={moveDoc.isPending}>
            {t("docMoveSubmit")}
          </Button>
        </div>
      </form>
    </Dialog>
  );
}

function CreateFolderModal({
  folders,
  defaultParentId,
  onClose,
}: {
  folders: readonly DocFolder[];
  defaultParentId?: string | null;
  onClose: () => void;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const createFolder = useCreateDocFolderMutation(api, workspace.id);
  const [name, setName] = useState("");
  const [parentId, setParentId] = useState(defaultParentId ?? "");
  const [nameError, setNameError] = useState<string>();

  function handleSubmit(event: FormEvent) {
    event.preventDefault();
    const trimmed = name.trim();
    if (!trimmed) {
      setNameError(t("docsFolderNameRequired"));
      return;
    }
    setNameError(undefined);
    createFolder.reset();
    createFolder.mutate(
      {
        name: trimmed,
        parentId: parentId || null,
      },
      { onSuccess: () => onClose() },
    );
  }

  return (
    <Dialog title={t("docsFolderCreateDialogTitle")} onClose={onClose} size="md">
      <form className="grid gap-3.5" onSubmit={handleSubmit} noValidate>
        {createFolder.isError && (
          <Callout tone="warning" role="alert">
            {errorMessage(createFolder.error)}
          </Callout>
        )}
        <Field label={t("docsFolderNameLabel")} error={nameError}>
          {(props) => (
            <Input
              {...props}
              autoFocus
              value={name}
              placeholder={t("docsFolderNamePlaceholder")}
              onChange={(event) => {
                setName(event.currentTarget.value);
                if (nameError) setNameError(undefined);
              }}
            />
          )}
        </Field>
        <Field label={t("docsFolderParentLabel")}>
          {(props) => (
            <Select
              {...props}
              value={parentId}
              onChange={(event) => setParentId(event.currentTarget.value)}
            >
              <option value="">{t("docsFolderRootOption")}</option>
              {folders.map((folder) => (
                <option key={folder.id} value={folder.id}>
                  {folder.name}
                </option>
              ))}
            </Select>
          )}
        </Field>
        <div className="flex justify-end gap-2">
          <Button type="button" variant="ghost" onClick={onClose}>
            {t("cancel")}
          </Button>
          <Button type="submit" loading={createFolder.isPending}>
            {t("docsFolderCreateSubmit")}
          </Button>
        </div>
      </form>
    </Dialog>
  );
}

function RenameFolderModal({
  folder,
  onClose,
}: {
  folder: DocFolder;
  onClose: () => void;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const updateFolder = useUpdateDocFolderMutation(api, workspace.id);
  const [name, setName] = useState(folder.name);
  const [nameError, setNameError] = useState<string>();

  function handleSubmit(event: FormEvent) {
    event.preventDefault();
    const trimmed = name.trim();
    if (!trimmed) {
      setNameError(t("docsFolderNameRequired"));
      return;
    }
    setNameError(undefined);
    updateFolder.reset();
    updateFolder.mutate(
      { id: folder.id, input: { name: trimmed } },
      { onSuccess: () => onClose() },
    );
  }

  return (
    <Dialog title={t("docsFolderRenameDialogTitle")} onClose={onClose} size="md">
      <form className="grid gap-3.5" onSubmit={handleSubmit} noValidate>
        {updateFolder.isError && (
          <Callout tone="warning" role="alert">
            {errorMessage(updateFolder.error)}
          </Callout>
        )}
        <Field label={t("docsFolderNameLabel")} error={nameError}>
          {(props) => (
            <Input
              {...props}
              autoFocus
              value={name}
              placeholder={t("docsFolderNamePlaceholder")}
              onChange={(event) => {
                setName(event.currentTarget.value);
                if (nameError) setNameError(undefined);
              }}
            />
          )}
        </Field>
        <div className="flex justify-end gap-2">
          <Button type="button" variant="ghost" onClick={onClose}>
            {t("cancel")}
          </Button>
          <Button type="submit" loading={updateFolder.isPending}>
            {t("docsFolderRenameSubmit")}
          </Button>
        </div>
      </form>
    </Dialog>
  );
}

function MoveFolderModal({
  folder,
  folders,
  onClose,
}: {
  folder: DocFolder;
  folders: readonly DocFolder[];
  onClose: () => void;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const moveFolder = useMoveDocFolderMutation(api, workspace.id);
  const [parentId, setParentId] = useState(folder.parentId ?? "");

  const blocked = useMemo(
    () => collectDescendantFolderIds(folders, folder.id),
    [folders, folder.id],
  );
  const candidates = useMemo(
    () => folders.filter((item) => !blocked.has(item.id)),
    [folders, blocked],
  );

  function handleSubmit(event: FormEvent) {
    event.preventDefault();
    moveFolder.reset();
    moveFolder.mutate(
      { id: folder.id, input: { parentId: parentId || null } },
      { onSuccess: () => onClose() },
    );
  }

  return (
    <Dialog title={t("docsFolderMoveDialogTitle")} onClose={onClose} size="md">
      <form className="grid gap-3.5" onSubmit={handleSubmit}>
        {moveFolder.isError && (
          <Callout tone="warning" role="alert">
            {errorMessage(moveFolder.error)}
          </Callout>
        )}
        <Field label={t("docsFolderParentLabel")} hint={t("docsFolderMoveCycleHint")}>
          {(props) => (
            <Select
              {...props}
              value={parentId}
              onChange={(event) => setParentId(event.currentTarget.value)}
            >
              <option value="">{t("docsFolderRootOption")}</option>
              {candidates.map((candidate) => (
                <option key={candidate.id} value={candidate.id}>
                  {candidate.name}
                </option>
              ))}
            </Select>
          )}
        </Field>
        <div className="flex justify-end gap-2">
          <Button type="button" variant="ghost" onClick={onClose}>
            {t("cancel")}
          </Button>
          <Button type="submit" loading={moveFolder.isPending}>
            {t("docMoveSubmit")}
          </Button>
        </div>
      </form>
    </Dialog>
  );
}

export default function DocFolderDialogs({
  dialog,
  folders,
  allDocs,
  projects,
  defaultProjectId,
  onCreatedDoc,
  onDeletedDoc,
  onClose,
}: {
  dialog: DocSidebarDialogState;
  folders: readonly DocFolder[];
  allDocs: readonly DocSummary[];
  projects: readonly ProjectListItem[];
  defaultProjectId?: string | null;
  onCreatedDoc: (doc: DocDetail) => void;
  onDeletedDoc: (docId: string) => void;
  onClose: () => void;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const deleteDoc = useDeleteDocMutation(api, workspace.id);
  const deleteFolder = useDeleteDocFolderMutation(api, workspace.id);

  switch (dialog.kind) {
    case "create-doc":
      return (
        <CreateDocModal
          docs={allDocs}
          folders={folders}
          projects={projects}
          defaultFolderId={dialog.folderId}
          defaultParentId={dialog.parentId}
          defaultProjectId={defaultProjectId}
          onCreated={onCreatedDoc}
          onClose={onClose}
        />
      );
    case "rename-doc":
      return <RenameDocModal doc={dialog.doc} onClose={onClose} />;
    case "move-doc":
      return (
        <MoveDocAnywhereModal
          doc={dialog.doc}
          folders={folders}
          allDocs={allDocs}
          onClose={onClose}
        />
      );
    case "delete-doc":
      return (
        <ConfirmDialog
          title={t("docDeleteConfirmTitle")}
          cancelLabel={t("cancel")}
          pending={deleteDoc.isPending}
          error={deleteDoc.isError ? errorMessage(deleteDoc.error) : undefined}
          onClose={onClose}
          onConfirm={() =>
            deleteDoc.mutate(dialog.doc.id, {
              onSuccess: () => {
                onClose();
                onDeletedDoc(dialog.doc.id);
              },
            })
          }
        >
          {t("docDeleteConfirmBody", { title: dialog.doc.title })}
        </ConfirmDialog>
      );
    case "create-folder":
      return (
        <CreateFolderModal
          folders={folders}
          defaultParentId={dialog.parentId}
          onClose={onClose}
        />
      );
    case "rename-folder":
      return <RenameFolderModal folder={dialog.folder} onClose={onClose} />;
    case "move-folder":
      return <MoveFolderModal folder={dialog.folder} folders={folders} onClose={onClose} />;
    case "delete-folder":
      return (
        <ConfirmDialog
          title={t("docsFolderDeleteConfirmTitle")}
          cancelLabel={t("cancel")}
          pending={deleteFolder.isPending}
          error={deleteFolder.isError ? errorMessage(deleteFolder.error) : undefined}
          onClose={onClose}
          onConfirm={() =>
            deleteFolder.mutate(dialog.folder.id, {
              onSuccess: () => onClose(),
            })
          }
        >
          {t("docsFolderDeleteConfirmBody", { name: dialog.folder.name })}
        </ConfirmDialog>
      );
  }
}
