"use client";

import { usePublicServerUrl } from "../platform/desktop-bridge";
import {
  DELIVERABLE_KINDS,
  deliverableDownloadUrl,
  paths,
  useCreateIssueDeliverableMutation,
  useCreateIssueDeliverableVersionMutation,
  useDeleteIssueDeliverableMutation,
  useDocs,
  useIssueDeliverables,
  type Agent,
  type DeliverableKind,
  type DeliverableKindInput,
  type IssueDeliverable,
  type IssueDeliverableVersion,
  type IssueDetail,
  type Member,
} from "@baton/core";
import {
  Badge,
  Button,
  buttonClassName,
  Callout,
  ConfirmDialog,
  CopyButton,
  Dialog,
  DialogBody,
  DialogFooter,
  Field,
  Input,
  PlusIcon,
  SegmentedControl,
  Select,
  Textarea,
  type BadgeTone,
} from "@baton/ui";
import { useId, useMemo, useState } from "react";
import { formatByteSize, formatDateTimeShort, t, type MessageKey } from "../i18n";
import { isHttpUrl } from "../runs/run-display";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useIsGuest, useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";
import { LoadFeedback } from "../shared/load-feedback";
import { actorLabel } from "./issue-display";

const kindLabelMap: Record<DeliverableKind, { label: MessageKey; tone: BadgeTone }> = {
  document: { label: "deliverableKindDocument", tone: "info" },
  file: { label: "deliverableKindFile", tone: "neutral" },
  report: { label: "deliverableKindReport", tone: "accent" },
  spreadsheet: { label: "deliverableKindSpreadsheet", tone: "info" },
  link: { label: "deliverableKindLink", tone: "neutral" },
  unknown: { label: "deliverableKindUnknown", tone: "neutral" },
};

type SourceMode = "upload" | "doc" | "url";

function buildPermalinkUrl(origin: string, apiBase: string, deliverableId: string, version: number): string {
  const raw = deliverableDownloadUrl(apiBase, deliverableId, version);
  if (/^https?:\/\//iu.test(raw)) return raw;
  return `${origin}${raw}`;
}

export function DeliverableDialog({
  issueId,
  deliverable,
  onClose,
}: {
  issueId: string;
  deliverable?: IssueDeliverable;
  onClose: () => void;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const createDeliverable = useCreateIssueDeliverableMutation(api, workspace.id);
  const createVersion = useCreateIssueDeliverableVersionMutation(api, workspace.id);
  const docsQuery = useDocs(api, workspace.id);
  const docs = docsQuery.data?.docs ?? [];

  const initialSource: SourceMode = deliverable?.currentDocId
    ? "doc"
    : deliverable?.currentUrl && !deliverable.currentAttachmentId
      ? "url"
      : "upload";

  const [sourceMode, setSourceMode] = useState<SourceMode>(initialSource);
  const [title, setTitle] = useState(deliverable?.title ?? "");
  const [slotKey, setSlotKey] = useState("");
  const [kind, setKind] = useState<DeliverableKindInput>(
    deliverable && deliverable.kind !== "unknown" ? deliverable.kind : "file",
  );
  const [selectedFile, setSelectedFile] = useState<File | null>(null);
  const [selectedDocId, setSelectedDocId] = useState(deliverable?.currentDocId ?? "");
  const [externalUrl, setExternalUrl] = useState(
    deliverable?.currentUrl && !deliverable.currentAttachmentId ? deliverable.currentUrl : "",
  );
  const [changeNote, setChangeNote] = useState("");
  const [uploading, setUploading] = useState(false);
  const [fieldError, setFieldError] = useState<string>();
  const [submitError, setSubmitError] = useState<string>();

  const selectedDoc = useMemo(
    () => docs.find((doc) => doc.id === selectedDocId),
    [docs, selectedDocId],
  );

  const isVersionMode = Boolean(deliverable);
  const nextVersion = (deliverable?.currentVersion ?? 0) + 1;
  const busy = uploading || createDeliverable.isPending || createVersion.isPending;

  async function handleSubmit(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setFieldError(undefined);
    setSubmitError(undefined);

    const trimmedTitle = title.trim();
    if (!isVersionMode && !trimmedTitle) {
      setFieldError(t("deliverableTitleRequired"));
      return;
    }

    if (sourceMode === "upload" && !selectedFile) {
      setFieldError(t("deliverableFileRequired"));
      return;
    }
    if (sourceMode === "doc" && !selectedDocId) {
      setFieldError(t("deliverableDocRequired"));
      return;
    }
    if (sourceMode === "url" && !isHttpUrl(externalUrl.trim())) {
      setFieldError(t("deliverableUrlRequired"));
      return;
    }

    try {
      let attachmentId: string | undefined;
      if (sourceMode === "upload" && selectedFile) {
        setUploading(true);
        const uploaded = await api.uploadAttachment(selectedFile);
        attachmentId = uploaded.id;
      }

      if (deliverable) {
        await createVersion.mutateAsync({
          issueId,
          deliverableId: deliverable.id,
          input: {
            ...(trimmedTitle && trimmedTitle !== deliverable.title ? { title: trimmedTitle } : {}),
            ...(sourceMode === "upload" ? { attachmentId } : {}),
            ...(sourceMode === "doc" ? { docId: selectedDocId } : {}),
            ...(sourceMode === "url" ? { externalUrl: externalUrl.trim() } : {}),
            ...(changeNote.trim() ? { changeNote: changeNote.trim() } : {}),
          },
        });
      } else {
        await createDeliverable.mutateAsync({
          issueId,
          input: {
            title: trimmedTitle,
            ...(slotKey.trim() ? { slotKey: slotKey.trim() } : {}),
            kind,
            ...(sourceMode === "upload" ? { attachmentId } : {}),
            ...(sourceMode === "doc" ? { docId: selectedDocId } : {}),
            ...(sourceMode === "url" ? { externalUrl: externalUrl.trim() } : {}),
            ...(changeNote.trim() ? { changeNote: changeNote.trim() } : {}),
          },
        });
      }
      onClose();
    } catch (err) {
      setSubmitError(errorMessage(err));
    } finally {
      setUploading(false);
    }
  }

  return (
    <Dialog
      title={
        deliverable
          ? t("deliverableDialogVersionTitle", {
              title: deliverable.title,
              from: deliverable.currentVersion,
              to: nextVersion,
            })
          : t("deliverableDialogCreateTitle")
      }
      size="lg"
      busy={busy}
      onClose={onClose}
    >
      <form onSubmit={(event) => { void handleSubmit(event); }}>
        <fieldset disabled={busy} className="grid min-w-0 gap-4">
          <SegmentedControl<SourceMode>
            label={t("deliverableSourceLabel")}
            value={sourceMode}
            onChange={(next) => {
              setSourceMode(next);
              setFieldError(undefined);
              if (!isVersionMode) {
                if (next === "doc") setKind("document");
                else if (next === "url") setKind("link");
              }
            }}
            options={[
              { value: "upload", label: t("deliverableSourceUpload") },
              { value: "doc", label: t("deliverableSourceDoc") },
              { value: "url", label: t("deliverableSourceUrl") },
            ]}
          />

          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={t("deliverableTitleLabel")}>
              {(control) => (
                <Input
                  {...control}
                  autoFocus={!isVersionMode}
                  value={title}
                  placeholder={t("deliverableTitlePlaceholder")}
                  onChange={(event) => {
                    setTitle(event.currentTarget.value);
                    if (fieldError) setFieldError(undefined);
                  }}
                />
              )}
            </Field>

            {!isVersionMode && (
              <Field label={t("deliverableKindLabel")}>
                {(control) => (
                  <Select
                    {...control}
                    value={kind}
                    onChange={(event) => setKind(event.currentTarget.value as DeliverableKindInput)}
                  >
                    {DELIVERABLE_KINDS.map((item) => (
                      <option key={item} value={item}>
                        {t(kindLabelMap[item].label)}
                      </option>
                    ))}
                  </Select>
                )}
              </Field>
            )}
          </div>

          {!isVersionMode && (
            <Field label={t("deliverableSlotKeyLabel")}>
              {(control) => (
                <Input
                  {...control}
                  className="font-mono text-caption"
                  value={slotKey}
                  placeholder={t("deliverableSlotKeyPlaceholder")}
                  onChange={(event) => setSlotKey(event.currentTarget.value)}
                />
              )}
            </Field>
          )}

          {sourceMode === "upload" && (
            <Field label={t("deliverableFilePickerLabel")}>
              {(control) => (
                <div className="grid gap-1.5">
                  <Input
                    {...control}
                    type="file"
                    onChange={(event) => {
                      const picked = event.currentTarget.files?.[0] ?? null;
                      setSelectedFile(picked);
                      setFieldError(undefined);
                      if (picked && !title.trim() && !isVersionMode) {
                        setTitle(picked.name);
                      }
                    }}
                  />
                  {selectedFile && (
                    <p className="text-caption text-muted">
                      {selectedFile.name} · {formatByteSize(selectedFile.size)}
                    </p>
                  )}
                </div>
              )}
            </Field>
          )}

          {sourceMode === "doc" && (
            <Field
              label={t("deliverableDocPickerLabel")}
              hint={
                selectedDoc
                  ? t("deliverableDocSnapshotHint", { revision: selectedDoc.revision })
                  : undefined
              }
            >
              {(control) => (
                <Select
                  {...control}
                  value={selectedDocId}
                  onChange={(event) => {
                    const nextId = event.currentTarget.value;
                    setSelectedDocId(nextId);
                    setFieldError(undefined);
                    const matched = docs.find((doc) => doc.id === nextId);
                    if (matched && !title.trim() && !isVersionMode) {
                      setTitle(matched.title);
                    }
                  }}
                >
                  <option value="">{t("deliverableDocPickerPlaceholder")}</option>
                  {docs.map((doc) => (
                    <option key={doc.id} value={doc.id}>
                      {doc.title} ({t("docRevisionBadge", { revision: doc.revision })})
                    </option>
                  ))}
                </Select>
              )}
            </Field>
          )}

          {sourceMode === "url" && (
            <Field label={t("deliverableUrlLabel")}>
              {(control) => (
                <Input
                  {...control}
                  type="url"
                  value={externalUrl}
                  placeholder={t("deliverableUrlPlaceholder")}
                  onChange={(event) => {
                    setExternalUrl(event.currentTarget.value);
                    if (fieldError) setFieldError(undefined);
                  }}
                />
              )}
            </Field>
          )}

          <Field label={t("deliverableChangeNoteLabel")}>
            {(control) => (
              <Textarea
                {...control}
                rows={2}
                value={changeNote}
                placeholder={t("deliverableChangeNotePlaceholder")}
                onChange={(event) => setChangeNote(event.currentTarget.value)}
              />
            )}
          </Field>

          {(fieldError || submitError) && (
            <Callout tone="warning" role="alert">
              {fieldError ?? submitError}
            </Callout>
          )}

          <div className="flex flex-wrap justify-end gap-2">
            <Button variant="ghost" onClick={onClose}>
              {t("cancel")}
            </Button>
            <Button type="submit" loading={busy}>
              {deliverable
                ? t("deliverableSubmitVersion", { version: nextVersion })
                : t("deliverableSubmitCreate")}
            </Button>
          </div>
        </fieldset>
      </form>
    </Dialog>
  );
}

export function DeliverableVersionsDialog({
  deliverable,
  apiBase,
  slug,
  members,
  membersTruncated,
  agents,
  onClose,
}: {
  deliverable: IssueDeliverable;
  apiBase: string;
  slug: string;
  members: readonly Member[];
  membersTruncated?: boolean;
  agents?: readonly Agent[];
  onClose: () => void;
}) {
  const publicUrl = usePublicServerUrl();
  const sortedVersions = useMemo<readonly IssueDeliverableVersion[]>(() => {
    if (deliverable.versions.length > 0) {
      return [...deliverable.versions].sort((a, b) => b.version - a.version);
    }
    return [
      {
        id: `${deliverable.id}-v${deliverable.currentVersion}`,
        deliverableId: deliverable.id,
        issueId: deliverable.issueId,
        version: deliverable.currentVersion,
        attachmentId: deliverable.currentAttachmentId,
        docId: deliverable.currentDocId,
        docRevision: deliverable.currentDocRevision,
        externalUrl: deliverable.currentUrl,
        filename: deliverable.currentFilename,
        contentType: deliverable.currentContentType,
        size: deliverable.currentSize,
        changeNote: "",
        authorType: deliverable.createdByType,
        authorId: deliverable.createdById,
        createdAt: deliverable.updatedAt,
      },
    ];
  }, [deliverable]);

  return (
    <Dialog
      title={t("deliverableVersionsDialogTitle", { title: deliverable.title })}
      size="lg"
      onClose={onClose}
    >
      <DialogBody>
        <ul className="grid gap-2.5">
          {sortedVersions.map((ver) => {
            const isLatest = ver.version === deliverable.currentVersion;
            const isAccepted = deliverable.acceptedVersion !== null && ver.version === deliverable.acceptedVersion;
            const author = actorLabel(
              { type: ver.authorType, id: ver.authorId },
              members,
              membersTruncated,
              agents,
            );
            const downloadHref = deliverableDownloadUrl(apiBase, deliverable.id, ver.version);
            const permalink = buildPermalinkUrl(publicUrl, apiBase, deliverable.id, ver.version);

            return (
              <li
                key={ver.id}
                className="grid gap-2 rounded-control border border-divider bg-surface-subtle/40 p-3 text-caption"
              >
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <Badge tone="info">{t("docRevisionBadge", { revision: ver.version })}</Badge>
                    {isLatest && <Badge tone="neutral">{t("deliverableVersionLatestBadge")}</Badge>}
                    {isAccepted && (
                      <Badge tone="success">
                        {t("deliverableAcceptedFrozen", { version: ver.version })}
                      </Badge>
                    )}
                    {ver.filename && (
                      <span className="font-mono text-dense text-ink wrap-anywhere">{ver.filename}</span>
                    )}
                    {ver.size > 0 && (
                      <span className="text-dense text-muted">{formatByteSize(ver.size)}</span>
                    )}
                    {ver.docId && (
                      <NavigationLink
                        href={paths.doc(slug, ver.docId)}
                        className="text-dense font-medium text-action"
                      >
                        {t("deliverableDocRevisionRef", { revision: ver.docRevision ?? 1 })}
                      </NavigationLink>
                    )}
                  </div>
                  <span className="text-dense text-muted">
                    {author} · {formatDateTimeShort(ver.createdAt)}
                  </span>
                </div>

                {ver.changeNote && (
                  <p className="whitespace-pre-wrap wrap-anywhere text-ink">{ver.changeNote}</p>
                )}

                {ver.externalUrl && isHttpUrl(ver.externalUrl) && (
                  <a
                    href={ver.externalUrl}
                    target="_blank"
                    rel="noopener noreferrer"
                    className="font-mono text-dense text-action hover:underline wrap-anywhere"
                  >
                    {ver.externalUrl}
                  </a>
                )}

                <div className="flex flex-wrap items-center gap-2 pt-0.5">
                  <a
                    href={downloadHref}
                    target="_blank"
                    rel="noopener noreferrer"
                    className={buttonClassName({ variant: "secondary", size: "sm" })}
                  >
                    {t("deliverableVersionDownload", { version: ver.version })}
                  </a>
                  <CopyButton
                    variant="ghost"
                    size="sm"
                    disabled={!publicUrl}
                    value={permalink}
                    copyLabel={t("deliverableCopyPermalink")}
                    copiedLabel={t("deliverablePermalinkCopied")}
                    failedLabel={t("deliverablePermalinkCopyFailed")}
                  />
                </div>
              </li>
            );
          })}
        </ul>
      </DialogBody>
      <DialogFooter>
        <Button variant="ghost" onClick={onClose}>
          {t("close")}
        </Button>
      </DialogFooter>
    </Dialog>
  );
}

export function IssueDeliverablesSection({
  issue,
  apiBase = "",
  members = [],
  membersTruncated,
  agents,
}: {
  issue: IssueDetail;
  apiBase?: string;
  members?: readonly Member[];
  membersTruncated?: boolean;
  agents?: readonly Agent[];
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const headingId = useId();
  const effectiveApiBase = apiBase || api.baseUrl || "";

  const deliverablesQuery = useIssueDeliverables(api, workspace.id, issue.id);
  const deleteDeliverable = useDeleteIssueDeliverableMutation(api, workspace.id);
  // A guest downloads deliverables; adding and replacing them is for members.
  const canManage = !useIsGuest();

  const deliverables = deliverablesQuery.data?.deliverables ?? [];

  const [createOpen, setCreateOpen] = useState(false);
  const [versionTarget, setVersionTarget] = useState<IssueDeliverable>();
  const [historyTarget, setHistoryTarget] = useState<IssueDeliverable>();
  const [deleteTarget, setDeleteTarget] = useState<IssueDeliverable>();

  return (
    <section
      aria-labelledby={headingId}
      className="grid gap-3 rounded-panel border border-divider p-4"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2">
          <h2 id={headingId} className="text-heading font-semibold text-ink">
            {t("deliverablesHeading")}
          </h2>
          {deliverables.length > 0 && (
            <Badge tone="neutral">{deliverables.length}</Badge>
          )}
        </div>
        {canManage && <Button variant="secondary" size="sm" onClick={() => setCreateOpen(true)}>
          <PlusIcon />
          {t("deliverableAddAction")}
        </Button>}
      </div>

      <LoadFeedback queries={[deliverablesQuery]} />

      {deliverables.length > 0 ? (
        <ul className="grid gap-2.5">
          {deliverables.map((item) => {
            const kindInfo = kindLabelMap[item.kind];
            const isExactAccepted =
              item.acceptedVersion !== null && item.acceptedVersion === item.currentVersion;
            const isUpdatedAfterAccept =
              item.acceptedVersion !== null && item.currentVersion > item.acceptedVersion;
            const versionCount = Math.max(item.versions.length, 1);

            return (
              <li
                key={item.id}
                className="grid gap-2.5 rounded-control border border-divider/90 bg-surface-subtle/35 p-3.5"
              >
                <div className="flex flex-wrap items-start justify-between gap-2">
                  <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                    <span className="font-semibold text-ink wrap-anywhere">{item.title}</span>
                    {item.slotKey && (
                      <code className="rounded-control border border-divider bg-surface px-1.5 py-0.5 font-mono text-dense text-muted">
                        {item.slotKey}
                      </code>
                    )}
                    <Badge tone={kindInfo.tone}>{t(kindInfo.label)}</Badge>
                    <Badge tone="info">
                      {t("docRevisionBadge", { revision: item.currentVersion })}
                    </Badge>
                  </div>

                  <div className="flex flex-wrap items-center gap-1.5">
                    {isExactAccepted && (
                      <Badge tone="success">
                        {t("deliverableAcceptedFrozen", { version: item.acceptedVersion! })}
                      </Badge>
                    )}
                    {isUpdatedAfterAccept && (
                      <>
                        <Badge tone="success">
                          {t("deliverableAcceptedBase", { version: item.acceptedVersion! })}
                        </Badge>
                        <Badge tone="warning">
                          {t("deliverablePendingReReview", {
                            current: item.currentVersion,
                            accepted: item.acceptedVersion!,
                          })}
                        </Badge>
                      </>
                    )}
                  </div>
                </div>

                <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-caption text-muted">
                  {item.currentDocId && (
                    <NavigationLink
                      href={paths.doc(workspace.slug, item.currentDocId)}
                      className="font-medium text-action"
                    >
                      {t("deliverableDocRevisionRef", { revision: item.currentDocRevision ?? 1 })}
                    </NavigationLink>
                  )}
                  {item.currentFilename && (
                    <span className="font-mono text-dense text-ink wrap-anywhere">
                      {item.currentFilename}
                    </span>
                  )}
                  {item.currentSize > 0 && (
                    <span className="text-dense">{formatByteSize(item.currentSize)}</span>
                  )}
                  {item.currentUrl && isHttpUrl(item.currentUrl) && !item.currentAttachmentId && (
                    <a
                      href={item.currentUrl}
                      target="_blank"
                      rel="noopener noreferrer"
                      className="font-mono text-dense text-action hover:underline wrap-anywhere"
                    >
                      {item.currentUrl}
                    </a>
                  )}
                </div>

                <div className="flex flex-wrap items-center gap-2 pt-0.5">
                  <a
                    href={deliverableDownloadUrl(effectiveApiBase, item.id)}
                    target="_blank"
                    rel="noopener noreferrer"
                    className={buttonClassName({ variant: "secondary", size: "sm" })}
                  >
                    {t("deliverableDownloadLatest")}
                  </a>
                  {canManage && <Button
                    variant="secondary"
                    size="sm"
                    onClick={() => setVersionTarget(item)}
                  >
                    {t("deliverableUploadNewVersion")}
                  </Button>}
                  <Button
                    variant="ghost"
                    size="sm"
                    onClick={() => setHistoryTarget(item)}
                  >
                    {t("deliverableHistoryCount", { count: versionCount })}
                  </Button>
                  {canManage && <Button
                    variant="ghost"
                    size="sm"
                    className="ml-auto text-danger-ink! hover:bg-danger-surface!"
                    onClick={() => {
                      deleteDeliverable.reset();
                      setDeleteTarget(item);
                    }}
                  >
                    {t("deliverableDeleteAction")}
                  </Button>}
                </div>
              </li>
            );
          })}
        </ul>
      ) : (
        deliverablesQuery.isSuccess && (
          <p className="text-caption text-muted">{t("deliverablesEmpty")}</p>
        )
      )}

      {createOpen && (
        <DeliverableDialog
          issueId={issue.id}
          onClose={() => setCreateOpen(false)}
        />
      )}

      {versionTarget && (
        <DeliverableDialog
          issueId={issue.id}
          deliverable={versionTarget}
          onClose={() => setVersionTarget(undefined)}
        />
      )}

      {historyTarget && (
        <DeliverableVersionsDialog
          deliverable={historyTarget}
          apiBase={effectiveApiBase}
          slug={workspace.slug}
          members={members}
          membersTruncated={membersTruncated}
          agents={agents}
          onClose={() => setHistoryTarget(undefined)}
        />
      )}

      {deleteTarget && (
        <ConfirmDialog
          title={t("deliverableDeleteConfirmTitle")}
          cancelLabel={t("cancel")}
          pending={deleteDeliverable.isPending}
          error={deleteDeliverable.isError ? errorMessage(deleteDeliverable.error) : undefined}
          onClose={() => setDeleteTarget(undefined)}
          onConfirm={() => {
            deleteDeliverable.mutate(
              { issueId: issue.id, deliverableId: deleteTarget.id },
              { onSuccess: () => setDeleteTarget(undefined) },
            );
          }}
        >
          <p className="text-muted">
            {t("deliverableDeleteConfirmBody", { title: deleteTarget.title })}
          </p>
        </ConfirmDialog>
      )}
    </section>
  );
}
