"use client";

import {
  collectDescendantDocIds,
  useCreateDocMutation,
  useMoveDocMutation,
  type DocDetail,
  type DocRevision,
  type DocSummary,
  type ProjectListItem,
} from "@baton/core";
import {
  Badge,
  Button,
  Callout,
  Dialog,
  DialogBody,
  DialogFooter,
  Field,
  Input,
  Select,
  Textarea,
} from "@baton/ui";
import { useMemo, useState } from "react";
import { formatDateTimeShort, t } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";

export function CreateDocDialog({
  docs,
  projects,
  defaultProjectId = null,
  onCreated,
  onClose,
}: {
  docs: readonly DocSummary[];
  projects: readonly ProjectListItem[];
  defaultProjectId?: string | null;
  onCreated: (doc: DocDetail) => void;
  onClose: () => void;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const createDoc = useCreateDocMutation(api, workspace.id);
  const [parentId,setParentId] = useState<string | null>(null);
  const [title, setTitle] = useState("");
  const [icon, setIcon] = useState("");
  const [projectId, setProjectId] = useState<string>(defaultProjectId ?? "");
  const [content, setContent] = useState("");
  const [titleError, setTitleError] = useState<string>();

  return (
    <Dialog
      title={t("docCreateDialogTitle")}
      size="lg"
      busy={createDoc.isPending}
      onClose={onClose}
    >
      <form
        onSubmit={(event) => {
          event.preventDefault();
          const trimmedTitle = title.trim();
          if (!trimmedTitle) {
            setTitleError(t("docTitleRequired"));
            return;
          }
          setTitleError(undefined);
          createDoc.mutate(
            {
              title: trimmedTitle,
              ...(icon.trim() ? { icon: icon.trim() } : {}),
              parentId,
              projectId: projectId || null,
              ...(content ? { content } : {}),
            },
            {
              onSuccess: (created) => {
                onCreated(created);
              },
            },
          );
        }}
      >
        <fieldset disabled={createDoc.isPending} className="grid min-w-0 gap-4">
          {docs.length > 0 && <Field label={t("docMoveParentLabel")}>{control =>
            <Select {...control} value={parentId ?? ""} onChange={event => setParentId(event.target.value || null)}>
              <option value="">{t("docMoveRootOption")}</option>
              {docs.filter(doc => !doc.archivedAt).map(doc => <option value={doc.id} key={doc.id}>{doc.title}</option>)}
            </Select>}</Field>}
          <div className="grid gap-3 sm:grid-cols-[minmax(0,1fr)_8.5rem]">
            <Field label={t("docTitleLabel")} error={titleError}>
              {(control) => (
                <Input
                  {...control}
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
              {(control) => (
                <Input
                  {...control}
                  value={icon}
                  placeholder={t("docIconPlaceholder")}
                  onChange={(event) => setIcon(event.currentTarget.value)}
                />
              )}
            </Field>
          </div>
          <Field label={t("docProjectLabel")}>
            {(control) => (
              <Select
                {...control}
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
            {(control) => (
              <Textarea
                {...control}
                rows={8}
                className="font-mono text-caption"
                value={content}
                placeholder={t("docContentPlaceholder")}
                onChange={(event) => setContent(event.currentTarget.value)}
              />
            )}
          </Field>
          {createDoc.isError && (
            <Callout tone="warning" role="alert">
              {errorMessage(createDoc.error)}
            </Callout>
          )}
          <div className="flex flex-wrap justify-end gap-2">
            <Button variant="ghost" onClick={onClose}>
              {t("cancel")}
            </Button>
            <Button type="submit" loading={createDoc.isPending}>
              {t("docCreateSubmit")}
            </Button>
          </div>
        </fieldset>
      </form>
    </Dialog>
  );
}

export function MoveDocDialog({
  doc,
  allDocs,
  onClose,
}: {
  doc: DocSummary;
  allDocs: readonly DocSummary[];
  onClose: () => void;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const moveDoc = useMoveDocMutation(api, workspace.id);
  const [targetParentId, setTargetParentId] = useState<string>(doc.parentId ?? "");

  const excludedIds = useMemo(() => collectDescendantDocIds(allDocs, doc.id), [allDocs, doc.id]);
  const eligibleParents = useMemo(
    () => allDocs.filter((candidate) => !excludedIds.has(candidate.id) && candidate.archivedAt === null),
    [allDocs, excludedIds],
  );

  return (
    <Dialog title={t("docMoveDialogTitle")} busy={moveDoc.isPending} onClose={onClose}>
      <form
        onSubmit={(event) => {
          event.preventDefault();
          const nextParentId = targetParentId || null;
          if (nextParentId === doc.parentId) {
            onClose();
            return;
          }
          moveDoc.mutate(
            { id: doc.id, input: { parentId: nextParentId } },
            { onSuccess: () => onClose() },
          );
        }}
      >
        <fieldset disabled={moveDoc.isPending} className="grid min-w-0 gap-4">
          <Field label={t("docMoveParentLabel")} hint={t("docMoveCycleHint")}>
            {(control) => (
              <Select
                {...control}
                value={targetParentId}
                onChange={(event) => setTargetParentId(event.currentTarget.value)}
              >
                <option value="">{t("docMoveRootOption")}</option>
                {eligibleParents.map((candidate) => (
                  <option key={candidate.id} value={candidate.id}>
                    {candidate.icon ? `${candidate.icon} ${candidate.title}` : candidate.title}
                  </option>
                ))}
              </Select>
            )}
          </Field>
          {moveDoc.isError && (
            <Callout tone="warning" role="alert">
              {errorMessage(moveDoc.error)}
            </Callout>
          )}
          <div className="flex flex-wrap justify-end gap-2">
            <Button variant="ghost" onClick={onClose}>
              {t("cancel")}
            </Button>
            <Button type="submit" loading={moveDoc.isPending}>
              {t("docMoveSubmit")}
            </Button>
          </div>
        </fieldset>
      </form>
    </Dialog>
  );
}

export type DiffLine = { kind: "same" | "added" | "removed"; text: string };

export function buildSimpleLineDiff(olderText: string, currentText: string): DiffLine[] {
  const older = olderText.split(/\r?\n/u);
  const current = currentText.split(/\r?\n/u);
  const lines: DiffLine[] = [];
  let i = 0;
  let j = 0;
  while (i < older.length || j < current.length) {
    if (i < older.length && j < current.length && older[i] === current[j]) {
      lines.push({ kind: "same", text: older[i]! });
      i += 1;
      j += 1;
    } else if (j < current.length && (i >= older.length || older[i + 1] !== current[j])) {
      if (i < older.length && older[i] !== current[j]) {
        lines.push({ kind: "removed", text: older[i]! });
        i += 1;
      }
      if (j < current.length) {
        lines.push({ kind: "added", text: current[j]! });
        j += 1;
      }
    } else if (i < older.length) {
      lines.push({ kind: "removed", text: older[i]! });
      i += 1;
    }
  }
  return lines;
}

export type DocRevisionSummaryItem = Pick<DocRevision, "revision" | "summary"> &
  Partial<Pick<DocRevision, "title" | "content" | "group_revision" | "contributors">>;

const ROLLBACK_SUMMARY_RE = /^Rollback to v([1-9]\d*)$/u;

export function docRevisionSummary(
  revision: DocRevisionSummaryItem,
  revisions?: readonly DocRevisionSummaryItem[],
): string {
  if (revision.revision === 1 && revision.summary === "Initial version") {
    return t("docHistoryInitialSummary");
  }
  const match = ROLLBACK_SUMMARY_RE.exec(revision.summary);
  if (match) {
    const target = Number(match[1]);
    const grouped = Boolean(revision.group_revision && revision.group_revision !== revision.revision);
    const live = Boolean(revision.contributors?.length);
    if (Number.isSafeInteger(target) && target >= 1 && target < revision.revision && !grouped && !live) {
      const targetRevision = revisions?.find(item => item.revision === target);
      const matchesTarget = !targetRevision || (
        (revision.title === undefined || targetRevision.title === undefined || revision.title === targetRevision.title) &&
        (revision.content === undefined || targetRevision.content === undefined || revision.content === targetRevision.content)
      );
      if (matchesTarget) {
        return t("docHistoryRollbackSummary", { revision: target });
      }
    }
  }
  return revision.summary || t("docHistoryNoSummary");
}

export function DocRevisionPreviewDialog({
  revision,
  revisions,
  currentDoc,
  pendingRollback,
  rollbackError,
  onRollback,
  onClose,
}: {
  revision: DocRevision;
  revisions?: readonly DocRevision[];
  currentDoc: DocDetail;
  pendingRollback: boolean;
  rollbackError?: string;
  onRollback: (targetRevision: number) => void;
  onClose: () => void;
}) {
  const diffLines = useMemo(
    () => buildSimpleLineDiff(revision.content, currentDoc.content),
    [currentDoc.content, revision.content],
  );
  const isCurrent = revision.revision === currentDoc.revision;

  return (
    <Dialog
      title={t("docHistoryPreviewDialogTitle", { revision: revision.revision })}
      size="lg"
      busy={pendingRollback}
      onClose={onClose}
    >
      <DialogBody>
        <div className="grid min-w-0 gap-4">
          <div className="flex flex-wrap items-center justify-between gap-2 rounded-control border border-divider bg-surface-subtle/40 px-3 py-2 text-caption">
            <div className="flex flex-wrap items-center gap-2">
              <Badge tone={isCurrent ? "success" : "info"}>
                {t("docRevisionBadge", { revision: revision.revision })}
              </Badge>
              <span className="font-medium text-ink">{revision.title}</span>
              <span className="text-muted">{docRevisionSummary(revision, revisions)}</span>
            </div>
            <span className="text-muted">{formatDateTimeShort(revision.createdAt)}</span>
          </div>

          {!isCurrent && (
            <section className="grid gap-1.5">
              <h3 className="text-caption font-semibold text-muted">
                {t("docHistoryDiffHeading", { current: currentDoc.revision })}
              </h3>
              <div className="max-h-56 overflow-auto rounded-control border border-divider bg-canvas p-2 font-mono text-dense">
                {diffLines.map((line, index) => (
                  <div
                    key={index}
                    className={`px-2 py-0.5 whitespace-pre-wrap wrap-anywhere ${
                      line.kind === "added"
                        ? "bg-success-surface/60 text-success-ink"
                        : line.kind === "removed"
                          ? "bg-danger-surface/60 text-danger-ink"
                          : "text-muted"
                    }`}
                  >
                    {line.kind === "added" ? `+ ${line.text}` : line.kind === "removed" ? `- ${line.text}` : `  ${line.text}`}
                  </div>
                ))}
              </div>
            </section>
          )}

          <section className="grid gap-1.5">
            <h3 className="text-caption font-semibold text-muted">
              {t("docHistorySnapshotHeading", { revision: revision.revision })}
            </h3>
            <pre className="max-h-64 overflow-auto rounded-control border border-divider bg-canvas p-3 font-mono text-caption whitespace-pre-wrap wrap-anywhere text-ink">
              {revision.content}
            </pre>
          </section>

          {rollbackError && (
            <Callout tone="warning" role="alert">
              {rollbackError}
            </Callout>
          )}
        </div>
      </DialogBody>
      <DialogFooter>
        {!isCurrent && !currentDoc.archivedAt && (
          <Button
            variant="secondary"
            loading={pendingRollback}
            onClick={() => onRollback(revision.revision)}
          >
            {t("docHistoryRollbackAction", { revision: revision.revision })}
          </Button>
        )}
        <Button variant="ghost" onClick={onClose}>
          {t("close")}
        </Button>
      </DialogFooter>
    </Dialog>
  );
}
