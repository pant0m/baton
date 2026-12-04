"use client";

import {
  useCreateDocFolderMutation,
  useDeleteDocFolderMutation,
  useDeleteDocMutation,
  useUpdateDocFolderMutation,
  useUpdateDocMutation,
  type DocFolder,
  type DocSummary,
} from "@baton/core";
import {
  Button,
  Callout,
  ConfirmDialog,
  Dialog,
  Field,
  Input,
  Select,
} from "@baton/ui";
import { useState, type FormEvent } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";
import { DocMoveDialog } from "./doc-move-dialog";

export type DocSidebarDialogState =
  | { kind: "rename-doc"; doc: DocSummary }
  | { kind: "move-doc"; doc: DocSummary }
  | { kind: "delete-doc"; doc: DocSummary }
  | { kind: "create-folder"; parentId?: string | null }
  | { kind: "rename-folder"; folder: DocFolder }
  | { kind: "move-folder"; folder: DocFolder }
  | { kind: "delete-folder"; folder: DocFolder };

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
    void updateDoc.mutateAsync({
      id: doc.id,
      input: {
        expectedRevision: doc.revision,
        title: trimmed,
      },
    }).then(onClose).catch(() => undefined);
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
    void createFolder.mutateAsync({
      name: trimmed,
      parentId: parentId || null,
    }).then(onClose).catch(() => undefined);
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
    void updateFolder.mutateAsync({ id: folder.id, input: { name: trimmed } }).then(onClose).catch(() => undefined);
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

export default function DocFolderDialogs({
  dialog,
  folders,
  allDocs,
  onDeletedDoc,
  onClose,
}: {
  dialog: DocSidebarDialogState;
  folders: readonly DocFolder[];
  allDocs: readonly DocSummary[];
  onDeletedDoc: (docId: string) => void;
  onClose: () => void;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const deleteDoc = useDeleteDocMutation(api, workspace.id);
  const deleteFolder = useDeleteDocFolderMutation(api, workspace.id);

  switch (dialog.kind) {
    case "rename-doc":
      return <RenameDocModal doc={dialog.doc} onClose={onClose} />;
    case "move-doc":
      return (
        <DocMoveDialog
          target={{ kind: "doc", doc: dialog.doc }}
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
          onConfirm={() => {
            void deleteDoc.mutateAsync(dialog.doc.id).then(() => {
              onClose();
              onDeletedDoc(dialog.doc.id);
            }).catch(() => undefined);
          }}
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
      return (
        <DocMoveDialog
          target={{ kind: "folder", folder: dialog.folder }}
          folders={folders}
          allDocs={allDocs}
          onClose={onClose}
        />
      );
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
