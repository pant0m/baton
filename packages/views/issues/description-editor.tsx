import type { IssueDetail, Member } from "@baton/core";
import { Button, Callout, CopyButton } from "@baton/ui";
import { lazy, Suspense, useId, useRef, useState } from "react";
import { t } from "../i18n";
import { useWorkspace } from "../platform/workspace-guard";
import { useIssueDescriptionDrafts } from "../shared/issue-view-provider";
import { Markdown } from "../shared/markdown";
import { CommentSelectionBubble, useOptionalAnnotationTray } from "./comment-annotations";
import { CommentEditor } from "./comment-editor";
import { useRevisionSave } from "./conflict-dialog";
import { useLiveDescriptionGrant } from "./live-description-mode";

const LiveDescription = lazy(() => import("./live-description"));

function nodeInsideElement(container: HTMLElement, node: Node | null): boolean {
  if (!node) return false;
  if (node === container) return true;
  return container.contains(node);
}

export function DescriptionEditor({ issue, members, membersReady, membersTruncated, apiBase, save, refetch }: {
  issue: IssueDetail;
  members: readonly Member[];
  membersReady: boolean;
  membersTruncated?: boolean;
  apiBase: string;
  /** `revision` is the description revision the edit started from. */
  save: (edit: { description: string; revision: number; removed: readonly string[]; uploaded: readonly string[]; overwrite: boolean }) => Promise<unknown>;
  refetch: () => Promise<IssueDetail>;
}) {
  const { slug } = useWorkspace();
  const drafts = useIssueDescriptionDrafts();
  const [recovery, setRecovery] = useState(() => drafts.find(issue.id));
  const canRecover = recovery !== undefined && recovery.markdown !== issue.description;
  const heading = useId();
  const bodyRef = useRef<HTMLDivElement>(null);
  const tray = useOptionalAnnotationTray();
  const [editing, setEditing] = useState<IssueDetail>();
  const [droppedFiles, setDroppedFiles] = useState<File[]>();
  const [dragging, setDragging] = useState(false);
  const [selectedQuote, setSelectedQuote] = useState<string | null>(null);
  const [removed, setRemoved] = useState<string[]>([]);
  const live = useLiveDescriptionGrant(issue.id);
  const revisionSave = useRevisionSave("description", async () => {
    clearDraft();
    await refetch();
    setEditing(undefined);
    setDroppedFiles(undefined);
  });

  function clearDraft() {
    drafts.clear(issue.id);
    setRecovery(undefined);
  }
  function persistDraft(markdown: string, baseRevision: number) {
    drafts.save(issue.id, { markdown, baseRevision, identifier: issue.identifier });
  }
  function beginEditing(files?: File[], draft?: string, revision = issue.descriptionRevision) {
    revisionSave.clearError();
    setRemoved([]);
    setSelectedQuote(null);
    setDroppedFiles(files && files.length > 0 ? files : undefined);
    setEditing(draft === undefined ? issue : { ...issue, description: draft, descriptionRevision: revision });
  }
  const liveGrant = editing || canRecover ? undefined : live.grant;

  function handleMouseUp() {
    if (!tray) return;
    const container = bodyRef.current;
    if (!container || typeof window === "undefined" || typeof window.getSelection !== "function") return;
    const selection = window.getSelection();
    if (!selection || selection.isCollapsed) return;
    const text = selection.toString().trim();
    if (!text) return;
    if (!nodeInsideElement(container, selection.anchorNode) || !nodeInsideElement(container, selection.focusNode)) return;
    setSelectedQuote(text);
  }

  function handleDoubleClick() {
    if (typeof window !== "undefined" && typeof window.getSelection === "function") {
      const selection = window.getSelection();
      if (selection && !selection.isCollapsed && selection.toString().trim().length > 0) {
        return;
      }
    }
    beginEditing();
  }

  return (
    <section
      id="issue-description"
      aria-labelledby={heading}
      onDragOver={event => {
        if (editing || canRecover || liveGrant || !event.dataTransfer.types.includes("Files")) return;
        event.preventDefault();
        if (!dragging) setDragging(true);
      }}
      onDragLeave={event => {
        if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setDragging(false);
      }}
      onDrop={event => {
        if (editing || canRecover || liveGrant) return;
        const files = Array.from(event.dataTransfer.files);
        setDragging(false);
        if (files.length === 0) return;
        event.preventDefault();
        beginEditing(files);
      }}
      className={`group/desc grid gap-3 border-t border-divider pt-5 transition-colors ${
        dragging ? "rounded-panel bg-info-surface/40 ring-2 ring-action/40" : ""
      }`}
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 id={heading} className="text-heading font-semibold tracking-tight">{t("issueDescription")}</h2>
        {!editing && !canRecover && !liveGrant && (
          <Button
            variant="ghost"
            size="sm"
            className="text-muted"
            onClick={() => beginEditing()}
          >
            {t("issueEditDescription")}
          </Button>
        )}
      </div>
      {!editing && canRecover && <Callout tone="warning">
        <p>{t("issueDescriptionDraft")}</p>
        <div className="mt-2 flex flex-wrap gap-2">
          <Button size="sm" onClick={() => beginEditing(undefined, recovery.markdown, recovery.baseRevision)}>{t("restoreLocalDraft")}</Button>
          <CopyButton value={recovery.markdown} copyLabel={t("copyLocalDraft")} copiedLabel={t("docCopied")} failedLabel={t("docCopyFailed")} />
          <Button size="sm" variant="ghost" onClick={clearDraft}>{t("docDiscardDraft")}</Button>
        </div>
      </Callout>}
      {editing ? (
        <>
          <CommentEditor
            initial={editing.description}
            attachments={editing.attachments}
            initialFiles={droppedFiles}
            issueId={issue.id}
            members={members}
            membersReady={membersReady}
            membersTruncated={membersTruncated}
            autoFocus
            label={t("issueDescription")}
            submitLabel={t("save")}
            previewBase={apiBase}
            required={false}
            error={revisionSave.error}
            pending={revisionSave.pending}
            statusHint={t("issueDraftSaved")}
            onMarkdownChange={markdown => {
              if (markdown !== issue.description || drafts.find(issue.id)) persistDraft(markdown, editing.descriptionRevision);
            }}
            onCancel={() => {
              clearDraft();
              setEditing(undefined);
              setDroppedFiles(undefined);
            }}
            onRemoveStoredAttachment={id => setRemoved(previous => [...previous, id])}
            onSubmit={(description, uploaded) => revisionSave.submit(description, editing.descriptionRevision, async (revision, overwrite) => {
              await save({ description, revision, removed, uploaded, overwrite });
              clearDraft();
              setEditing(undefined);
              setDroppedFiles(undefined);
            })}
          />
          {revisionSave.dialog}
        </>
      ) : liveGrant ? (
        <Suspense fallback={<Markdown source={issue.description} slug={slug} members={members} membersReady={membersReady}
          membersTruncated={membersTruncated} apiBase={apiBase} />}>
          <LiveDescription
            issue={issue}
            grant={liveGrant}
            members={members}
            membersReady={membersReady}
            membersTruncated={membersTruncated}
            apiBase={apiBase}
            onUnsynced={persistDraft}
            onSaved={clearDraft}
            onEnded={(reason, draft, retrySoon) => {
              live.end(reason, retrySoon);
              if (draft !== undefined) {
                persistDraft(draft, issue.descriptionRevision);
                beginEditing(undefined, draft);
              }
            }}
          />
        </Suspense>
      ) : issue.description ? (
        <div className="grid gap-2">
          <div
            ref={bodyRef}
            onMouseUp={handleMouseUp}
            onDoubleClick={canRecover ? undefined : handleDoubleClick}
            className="min-w-0 cursor-text rounded-control transition-colors hover:bg-surface-subtle/30"
          >
            <Markdown
              source={issue.description}
              slug={slug}
              members={members}
              membersReady={membersReady}
              membersTruncated={membersTruncated}
              apiBase={apiBase}
            />
          </div>
          {selectedQuote && tray && (
            <CommentSelectionBubble
              commentId={`description-${issue.id}`}
              quote={selectedQuote}
              authorLabel={t("issueDescription")}
              defaultAgentId={issue.assignee?.type === "agent" ? issue.assignee.id : undefined}
              onAdd={tray.addAnnotation}
              onDismiss={() => setSelectedQuote(null)}
            />
          )}
        </div>
      ) : !canRecover && (
        <button
          type="button"
          onClick={() => beginEditing()}
          className="w-full cursor-pointer rounded-control border border-dashed border-transparent px-2 py-2.5 text-start text-body text-muted transition-colors hover:border-divider hover:bg-surface-subtle/40 hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action"
        >
          {t("issueDescriptionAddPlaceholder")}
        </button>
      )}
    </section>
  );
}
