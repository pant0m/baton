"use client";

import {
  buildDocKnowledgeTree,
  collectDescendantDocIds,
  collectDescendantFolderIds,
  useMoveDocFolderMutation,
  useMoveDocMutation,
  type DocFolder,
  type DocFolderTreeNode,
  type DocSummary,
  type DocTreeNode,
} from "@baton/core";
import {
  Button,
  Callout,
  Dialog,
  DialogBody,
  DialogFooter,
  Icon,
} from "@baton/ui";
import { useMemo, useState, type FormEvent } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";

export type DocMoveTarget =
  | { kind: "doc"; doc: DocSummary }
  | { kind: "folder"; folder: DocFolder };

interface DestinationOption {
  key: string;
  label: string;
  depth: number;
  kind: "root" | "folder" | "doc";
  disabled: boolean;
}

function RootIcon() {
  return (
    <Icon className="size-3.5 shrink-0 text-muted">
      <path d="M4 5.5A1.5 1.5 0 0 1 5.5 4H11a2 2 0 0 1 2 2v13a1.5 1.5 0 0 0-1.5-1.5H5.5A1.5 1.5 0 0 1 4 16z" />
      <path d="M20 5.5A1.5 1.5 0 0 0 18.5 4H13a2 2 0 0 0-2 2v13a1.5 1.5 0 0 1 1.5-1.5h6A1.5 1.5 0 0 0 20 16z" />
    </Icon>
  );
}

function FolderOptionIcon() {
  return (
    <Icon className="size-3.5 shrink-0 text-muted">
      <path d="M3 6.5A1.5 1.5 0 0 1 4.5 5h4.2l1.6 2h9.2A1.5 1.5 0 0 1 21 8.5v9a1.5 1.5 0 0 1-1.5 1.5h-15A1.5 1.5 0 0 1 3 17.5z" />
    </Icon>
  );
}

function DocOptionIcon() {
  return (
    <Icon className="size-3.5 shrink-0 text-muted">
      <path d="M7 3.5h6.5L18 8v12.5H7z" />
      <path d="M13.5 3.5V8H18" />
    </Icon>
  );
}

function appendDocOptions(
  nodes: readonly DocTreeNode[],
  blockedDocIds: ReadonlySet<string>,
  out: DestinationOption[],
) {
  for (const node of nodes) {
    out.push({
      key: `doc:${node.doc.id}`,
      label: node.doc.title,
      depth: node.depth + 1,
      kind: "doc",
      disabled: blockedDocIds.has(node.doc.id),
    });
    appendDocOptions(node.children, blockedDocIds, out);
  }
}

function appendFolderOptions(
  nodes: readonly DocFolderTreeNode[],
  includeDocs: boolean,
  blockedFolderIds: ReadonlySet<string>,
  blockedDocIds: ReadonlySet<string>,
  out: DestinationOption[],
) {
  for (const node of nodes) {
    out.push({
      key: `folder:${node.folder.id}`,
      label: node.folder.name,
      depth: node.depth + 1,
      kind: "folder",
      disabled: blockedFolderIds.has(node.folder.id),
    });
    appendFolderOptions(node.subfolders, includeDocs, blockedFolderIds, blockedDocIds, out);
    if (includeDocs) {
      appendDocOptions(node.docs, blockedDocIds, out);
    }
  }
}

export function DocMoveDialog({
  target,
  folders,
  allDocs,
  onClose,
}: {
  target: DocMoveTarget;
  folders: readonly DocFolder[];
  allDocs: readonly DocSummary[];
  onClose: () => void;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const moveDoc = useMoveDocMutation(api, workspace.id);
  const moveFolder = useMoveDocFolderMutation(api, workspace.id);

  const currentKey =
    target.kind === "doc"
      ? target.doc.parentId
        ? `doc:${target.doc.parentId}`
        : target.doc.folderId
          ? `folder:${target.doc.folderId}`
          : "root"
      : target.folder.parentId
        ? `folder:${target.folder.parentId}`
        : "root";

  const [selected, setSelected] = useState(currentKey);

  const options = useMemo<DestinationOption[]>(() => {
    const activeDocs = allDocs.filter((item) => !item.archivedAt);
    const tree = buildDocKnowledgeTree(folders, activeDocs);
    const blockedDocIds =
      target.kind === "doc" ? collectDescendantDocIds(activeDocs, target.doc.id) : new Set<string>();
    const blockedFolderIds =
      target.kind === "folder"
        ? collectDescendantFolderIds(folders, target.folder.id)
        : new Set<string>();

    const out: DestinationOption[] = [
      {
        key: "root",
        label: t("docsFolderRootOption"),
        depth: 0,
        kind: "root",
        disabled: false,
      },
    ];
    appendFolderOptions(tree.folders, target.kind === "doc", blockedFolderIds, blockedDocIds, out);
    if (target.kind === "doc") {
      appendDocOptions(tree.rootDocs, blockedDocIds, out);
    }
    return out;
  }, [allDocs, folders, target]);

  const pending = moveDoc.isPending || moveFolder.isPending;
  const error = target.kind === "doc" ? moveDoc.error : moveFolder.error;
  const unchanged = selected === currentKey;
  const dialogTitle =
    target.kind === "doc" ? t("docMoveDialogTitle") : t("docsFolderMoveDialogTitle");
  const targetName = target.kind === "doc" ? target.doc.title : target.folder.name;

  function handleSubmit(event: FormEvent) {
    event.preventDefault();
    if (unchanged || pending) {
      onClose();
      return;
    }
    if (target.kind === "doc") {
      moveDoc.reset();
      const input = selected.startsWith("folder:")
        ? { parentId: null, folderId: selected.slice("folder:".length) }
        : selected.startsWith("doc:")
          ? { parentId: selected.slice("doc:".length), folderId: null }
          : { parentId: null, folderId: null };
      void moveDoc.mutateAsync({ id: target.doc.id, input }).then(onClose).catch(() => undefined);
    } else {
      moveFolder.reset();
      const parentId = selected.startsWith("folder:") ? selected.slice("folder:".length) : null;
      void moveFolder
        .mutateAsync({ id: target.folder.id, input: { parentId } })
        .then(onClose)
        .catch(() => undefined);
    }
  }

  return (
    <Dialog
      title={dialogTitle}
      header={
        <div className="grid min-w-0 gap-0.5">
          <span className="truncate text-heading font-semibold tracking-tight">{dialogTitle}</span>
          <span className="truncate text-caption text-muted">{targetName}</span>
        </div>
      }
      busy={pending}
      onClose={onClose}
      size="md"
    >
      <form className="flex min-h-0 flex-1 flex-col gap-3" onSubmit={handleSubmit}>
        {error !== null && error !== undefined && (
          <Callout tone="warning" role="alert">
            {errorMessage(error)}
          </Callout>
        )}
        <DialogBody>
          <div
            role="listbox"
            aria-label={t("docsDocMoveDestinationLabel")}
            className="grid max-h-80 min-w-0 gap-0.5 overflow-y-auto"
          >
            {options.map((option) => {
              const isSelected = selected === option.key;
              const isCurrent = option.key === currentKey;
              return (
                <button
                  key={option.key}
                  type="button"
                  role="option"
                  aria-selected={isSelected}
                  disabled={option.disabled}
                  onClick={() => setSelected(option.key)}
                  style={{ paddingLeft: `${0.5 + option.depth * 1}rem` }}
                  className={`flex min-h-8 w-full min-w-0 cursor-pointer items-center gap-2 rounded-control pr-2.5 text-left text-control transition-colors focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-action disabled:cursor-not-allowed disabled:opacity-40 ${
                    isSelected
                      ? "bg-info-surface/75 font-medium text-ink"
                      : "text-ink/90 hover:bg-surface-subtle"
                  }`}
                >
                  {option.kind === "root" ? (
                    <RootIcon />
                  ) : option.kind === "folder" ? (
                    <FolderOptionIcon />
                  ) : (
                    <DocOptionIcon />
                  )}
                  <span className="min-w-0 flex-1 truncate">{option.label}</span>
                  {isCurrent && (
                    <span className="shrink-0 text-caption text-muted">
                      {t("docMoveCurrentBadge")}
                    </span>
                  )}
                </button>
              );
            })}
          </div>
        </DialogBody>
        <DialogFooter>
          <div className="ml-auto flex flex-wrap justify-end gap-2">
            <Button type="button" variant="ghost" disabled={pending} onClick={onClose}>
              {t("cancel")}
            </Button>
            <Button type="submit" disabled={unchanged || pending} loading={pending}>
              {t("docMoveSubmit")}
            </Button>
          </div>
        </DialogFooter>
      </form>
    </Dialog>
  );
}
