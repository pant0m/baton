"use client";

import {
  parseUnifiedDiff,
  reviewDiffQueryOptions,
  useCreateReviewLineCommentMutation,
  useDeleteReviewLineCommentMutation,
  type ParsedDiffFile,
  type ReviewLineComment,
  type RunDiff,
  type RunDiffFileStatus,
} from "@baton/core";
import { Badge, Button, CopyButton, Callout, Checkbox, Field, Textarea, type BadgeTone } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { Fragment, useMemo, useRef, useState, type FormEvent } from "react";
import { formatDateTimeShort, t, type MessageKey } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";
import { resolveMachineName, useRuntimes } from "../shared/runtime-display";

export interface ReviewDiffPanelProps {
  showLocalMerge?: boolean;
  issueId: string;
  reviewId: string;
  canComment: boolean;
  isPendingReview: boolean;
  currentUserId: string;
  canAdmin: boolean;
}

interface DiffFileEntry {
  path: string;
  status: RunDiffFileStatus;
  additions: number;
  deletions: number;
  isBinary: boolean;
  parsed?: ParsedDiffFile;
}

interface DraftAnchor {
  filePath: string;
  lineSide: "new" | "old";
  lineNumber: number;
  codeSnippet: string;
}

const FILE_STATUS_TONES: Record<RunDiffFileStatus, BadgeTone> = {
  A: "success",
  M: "info",
  D: "danger",
  R: "warning",
  unknown: "neutral",
};

const FILE_STATUS_LABELS: Record<RunDiffFileStatus, MessageKey> = {
  A: "reviewDiffFileStatusA",
  M: "reviewDiffFileStatusM",
  D: "reviewDiffFileStatusD",
  R: "reviewDiffFileStatusR",
  unknown: "reviewDiffFileStatusM",
};

function shortSha(sha: string): string {
  const trimmed = sha.trim();
  return trimmed.length > 7 ? trimmed.slice(0, 7) : trimmed;
}

function inferParsedStatus(file: ParsedDiffFile): RunDiffFileStatus {
  if (file.isNew) return "A";
  if (file.isDeleted) return "D";
  if (file.oldPath && file.newPath && file.oldPath !== file.newPath) return "R";
  return "M";
}

function mergeDiffFiles(
  metaFiles: readonly {
    path: string;
    status: RunDiffFileStatus;
    additions: number;
    deletions: number;
    binary: boolean;
  }[],
  parsedFiles: readonly ParsedDiffFile[],
): DiffFileEntry[] {
  const parsedByPath = new Map<string, ParsedDiffFile>();
  for (const parsed of parsedFiles) {
    if (parsed.path && !parsedByPath.has(parsed.path)) parsedByPath.set(parsed.path, parsed);
    if (parsed.newPath && !parsedByPath.has(parsed.newPath)) parsedByPath.set(parsed.newPath, parsed);
    if (parsed.oldPath && !parsedByPath.has(parsed.oldPath)) parsedByPath.set(parsed.oldPath, parsed);
  }

  const entries: DiffFileEntry[] = [];
  const usedParsed = new Set<ParsedDiffFile>();

  for (const meta of metaFiles) {
    const parsed = parsedByPath.get(meta.path);
    if (parsed) usedParsed.add(parsed);
    entries.push({
      path: meta.path,
      status: meta.status,
      additions: meta.additions || parsed?.additions || 0,
      deletions: meta.deletions || parsed?.deletions || 0,
      isBinary: meta.binary || Boolean(parsed?.isBinary),
      parsed,
    });
  }

  for (const parsed of parsedFiles) {
    if (usedParsed.has(parsed)) continue;
    entries.push({
      path: parsed.path || parsed.newPath || parsed.oldPath,
      status: inferParsedStatus(parsed),
      additions: parsed.additions,
      deletions: parsed.deletions,
      isBinary: parsed.isBinary,
      parsed,
    });
  }

  return entries;
}

function LineCommentCard({
  comment,
  canDelete,
  deleting,
  onDelete,
}: {
  comment: ReviewLineComment;
  canDelete: boolean;
  deleting: boolean;
  onDelete: () => void;
}) {
  const authorLabel = comment.authorName || comment.authorId;
  const sideLabel = t(comment.lineSide === "old" ? "reviewDiffCommentSideOld" : "reviewDiffCommentSideNew");
  return (
    <div
      data-review-line-comment-id={comment.id}
      className="grid gap-1.5 rounded-control border border-divider bg-surface px-3 py-2 shadow-2xs"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-1.5 text-caption">
          <span className="font-medium text-ink">{authorLabel}</span>
          <Badge tone="neutral">{`${sideLabel} L${comment.lineNumber}`}</Badge>
          <time dateTime={comment.createdAt} className="text-dense text-muted tabular-nums">
            {formatDateTimeShort(comment.createdAt)}
          </time>
        </div>
        {canDelete && (
          <Button
            variant="ghost"
            size="sm"
            className="text-danger-ink! hover:bg-danger-surface!"
            loading={deleting}
            aria-label={t("reviewDiffCommentDeleteNamed", { line: comment.lineNumber })}
            onClick={onDelete}
          >
            {t("reviewDiffCommentDelete")}
          </Button>
        )}
      </div>
      <p className="text-control whitespace-pre-wrap text-ink wrap-anywhere">{comment.body}</p>
    </div>
  );
}

const safeMergeBranch = /^[a-zA-Z0-9][a-zA-Z0-9._/-]*$/;

export function LocalMergeCommand({ diff }: { diff: RunDiff | null | undefined }) {
  const runtimes = useRuntimes();
  if (!diff || !diff.cumulative || !diff.directory || diff.baseSha === diff.headSha || !safeMergeBranch.test(diff.branchName)) {
    return null;
  }
  const command = `git merge --no-ff ${diff.branchName}`;
  const machineName = runtimes.isSuccess ? resolveMachineName(runtimes.data.runtimes, diff.machineId) : undefined;
  const missing = runtimes.isSuccess && diff.machineId && !runtimes.data.runtimes.some(runtime => runtime.machineId === diff.machineId);
  return (
    <div className="grid gap-1">
      <p>
        {machineName
          ? t("deliveryMergeLocation", { machine: machineName, directory: diff.directory, target: diff.targetBranch ?? "" })
          : t(missing ? "deliveryMergeLocationMissingMachine" : "deliveryMergeDirectory", { directory: diff.directory, target: diff.targetBranch ?? "" })}
      </p>
      <div className="flex items-center gap-2">
        <code>{command}</code>
        <CopyButton value={command} copyLabel={t("deliveryCopyMerge")} copiedLabel={t("runCopied")} failedLabel={t("runCopyFailed")} />
      </div>
    </div>
  );
}

export function ReviewDiffPanel({
  issueId,
  reviewId,
  canComment,
  showLocalMerge = false,
  isPendingReview,
  currentUserId,
  canAdmin,
}: ReviewDiffPanelProps) {
  const api = useApi();
  const workspace = useWorkspace();
  const diffQuery = useQuery({
    ...reviewDiffQueryOptions(api, workspace.id, issueId, reviewId),
    retry: false,
  });
  const createComment = useCreateReviewLineCommentMutation(api, workspace.id);
  const deleteComment = useDeleteReviewLineCommentMutation(api, workspace.id);

  const [collapsed, setCollapsed] = useState(false);
  const [onlyChangedFiles, setOnlyChangedFiles] = useState(true);
  const [selectedFilePath, setSelectedFilePath] = useState<string>();
  const [draftAnchor, setDraftAnchor] = useState<DraftAnchor | null>(null);
  const [draftBody, setDraftBody] = useState("");
  // The saved comment can show up through realtime before the save resolves; by then the
  // reviewer may already be writing on another line, and that draft must stay open.
  const currentDraftAnchor = useRef(draftAnchor);
  currentDraftAnchor.current = draftAnchor;
  const [deletingCommentId, setDeletingCommentId] = useState<string>();

  const diff = diffQuery.data?.diff ?? null;
  const lineComments = useMemo(
    () => diffQuery.data?.lineComments ?? [],
    [diffQuery.data?.lineComments],
  );

  const parsedFiles = useMemo(
    () => (diff ? parseUnifiedDiff(diff.patchText) : []),
    [diff],
  );

  const fileEntries = useMemo(
    () => (diff ? mergeDiffFiles(diff.files, parsedFiles) : []),
    [diff, parsedFiles],
  );

  const commentCountsByFile = useMemo(() => {
    const counts = new Map<string, number>();
    for (const comment of lineComments) {
      counts.set(comment.filePath, (counts.get(comment.filePath) ?? 0) + 1);
    }
    return counts;
  }, [lineComments]);

  if (!diff) return null;

  const changedPaths = isPendingReview ? diffQuery.data?.changedFiles : null;
  const changedFiles = changedPaths ? new Set(changedPaths) : null;
  const filtered = changedFiles !== null && onlyChangedFiles;
  const visibleFiles = filtered ? fileEntries.filter(entry => changedFiles.has(entry.path)) : fileEntries;
  const hiddenCount = fileEntries.length - visibleFiles.length;
  const removedFiles = filtered ? new Set(changedFiles) : new Set<string>();
  for (const entry of visibleFiles) removedFiles.delete(entry.path);

  const activeFile = visibleFiles.find(entry => entry.path === selectedFilePath) ?? visibleFiles[0];
  const activeFileComments = activeFile
    ? lineComments.filter(comment => comment.filePath === activeFile.path)
    : [];
  const totalAdditions = diff.totalAdditions || fileEntries.reduce((sum, item) => sum + item.additions, 0);
  const totalDeletions = diff.totalDeletions || fileEntries.reduce((sum, item) => sum + item.deletions, 0);
  const shaRange = diff.baseSha && diff.headSha
    ? `${shortSha(diff.baseSha)}..${shortSha(diff.headSha)}`
    : shortSha(diff.headSha || diff.baseSha);

  function canDeleteComment(comment: ReviewLineComment): boolean {
    if (!isPendingReview) return false;
    if (canAdmin) return true;
    return comment.authorType === "member" && comment.authorId === currentUserId;
  }

  function openDraft(anchor: DraftAnchor) {
    createComment.reset();
    if (
      draftAnchor
      && draftAnchor.filePath === anchor.filePath
      && draftAnchor.lineSide === anchor.lineSide
      && draftAnchor.lineNumber === anchor.lineNumber
    ) {
      setDraftAnchor(null);
      setDraftBody("");
      return;
    }
    setDraftAnchor(anchor);
    setDraftBody("");
  }

  function handleSubmitComment(event: FormEvent) {
    event.preventDefault();
    if (!draftAnchor || createComment.isPending) return;
    const trimmed = draftBody.trim();
    if (!trimmed) return;
    const submitted = draftAnchor;
    void createComment.mutateAsync({
      issueId,
      reviewId,
      input: {
        filePath: draftAnchor.filePath,
        lineSide: draftAnchor.lineSide,
        lineNumber: draftAnchor.lineNumber,
        codeSnippet: draftAnchor.codeSnippet,
        body: trimmed,
      },
    }).then(() => {
      if (currentDraftAnchor.current !== submitted) return;
      setDraftBody("");
      setDraftAnchor(null);
    }).catch(() => undefined);
  }

  function handleDeleteComment(commentId: string) {
    if (deleteComment.isPending) return;
    setDeletingCommentId(commentId);
    void deleteComment.mutateAsync({ issueId, reviewId, commentId })
      .catch(() => undefined).finally(() => setDeletingCommentId(undefined));
  }

  const renderedCommentIds = new Set<string>();
  const renderedRows = activeFile?.parsed?.lines.map((line, lineIndex) => {
    if (line.type === "hunk") {
      return (
        <tr key={`hunk-${lineIndex}`} className="border-y border-divider/70 bg-info-surface/40">
          <td colSpan={4} className="px-3 py-1 font-mono text-dense text-muted">
            {line.content}
          </td>
        </tr>
      );
    }

    const anchorSide: "old" | "new" = line.type === "del" ? "old" : "new";
    const anchorLine = anchorSide === "old" ? line.oldLine : line.newLine;
    const canAddHere = isPendingReview && canComment && anchorLine !== null;

    const lineRowClass = line.type === "add"
      ? "bg-success-surface/35"
      : line.type === "del"
        ? "bg-danger-surface/35"
        : "bg-surface";
    const signChar = line.type === "add" ? "+" : line.type === "del" ? "-" : " ";
    const signClass = line.type === "add"
      ? "text-success-ink"
      : line.type === "del"
        ? "text-danger-ink"
        : "text-muted";

    const anchoredComments = activeFileComments.filter(comment => {
      if (renderedCommentIds.has(comment.id)) return false;
      if (comment.lineSide === "old" && line.oldLine !== null && comment.lineNumber === line.oldLine) {
        return true;
      }
      if (comment.lineSide === "new" && line.newLine !== null && comment.lineNumber === line.newLine) {
        return true;
      }
      return false;
    });
    for (const comment of anchoredComments) renderedCommentIds.add(comment.id);

    const isDraftHere = Boolean(
      draftAnchor
      && activeFile
      && draftAnchor.filePath === activeFile.path
      && draftAnchor.lineSide === anchorSide
      && draftAnchor.lineNumber === anchorLine,
    );

    return (
      <Fragment key={`line-${lineIndex}`}>
        <tr className={`group ${lineRowClass}`} data-diff-line-type={line.type}>
          <td className="w-11 border-r border-divider/60 px-2 py-0.5 text-right align-top font-mono text-dense text-muted select-none tabular-nums">
            {canAddHere && anchorSide === "old" ? (
              <button
                type="button"
                aria-label={t("reviewDiffAddCommentOnLine", { line: anchorLine })}
                onClick={() => openDraft({
                  filePath: activeFile.path,
                  lineSide: "old",
                  lineNumber: anchorLine,
                  codeSnippet: line.content,
                })}
                className="inline-flex w-full cursor-pointer items-center justify-end gap-1 rounded px-1 text-muted transition-colors hover:bg-action hover:text-on-action focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-action"
              >
                <span aria-hidden="true" className="opacity-0 group-hover:opacity-100">+</span>
                <span>{line.oldLine}</span>
              </button>
            ) : (
              <span>{line.oldLine ?? ""}</span>
            )}
          </td>
          <td className="w-11 border-r border-divider/60 px-2 py-0.5 text-right align-top font-mono text-dense text-muted select-none tabular-nums">
            {canAddHere && anchorSide === "new" ? (
              <button
                type="button"
                aria-label={t("reviewDiffAddCommentOnLine", { line: anchorLine })}
                onClick={() => openDraft({
                  filePath: activeFile.path,
                  lineSide: "new",
                  lineNumber: anchorLine,
                  codeSnippet: line.content,
                })}
                className="inline-flex w-full cursor-pointer items-center justify-end gap-1 rounded px-1 text-muted transition-colors hover:bg-action hover:text-on-action focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-action"
              >
                <span aria-hidden="true" className="opacity-0 group-hover:opacity-100">+</span>
                <span>{line.newLine}</span>
              </button>
            ) : (
              <span>{line.newLine ?? ""}</span>
            )}
          </td>
          <td className={`w-5 px-1.5 py-0.5 text-center align-top font-mono text-caption select-none ${signClass}`}>
            {signChar}
          </td>
          <td className="px-2 py-0.5 align-top font-mono text-caption whitespace-pre-wrap text-ink break-all">
            {line.content}
          </td>
        </tr>

        {anchoredComments.length > 0 && (
          <tr className="bg-surface-subtle/50">
            <td colSpan={4} className="border-y border-divider/70 px-3 py-2">
              <div className="grid gap-2">
                {anchoredComments.map(comment => (
                  <LineCommentCard
                    key={comment.id}
                    comment={comment}
                    canDelete={canDeleteComment(comment)}
                    deleting={deletingCommentId === comment.id && deleteComment.isPending}
                    onDelete={() => handleDeleteComment(comment.id)}
                  />
                ))}
              </div>
            </td>
          </tr>
        )}

        {isDraftHere && draftAnchor && (
          <tr className="bg-info-surface/30">
            <td colSpan={4} className="border-y border-action/40 px-3 py-2.5">
              <form className="grid gap-2" onSubmit={handleSubmitComment}>
                <p className="font-mono text-dense text-muted">
                  {t("reviewDiffCommentAnchor", { file: draftAnchor.filePath, line: draftAnchor.lineNumber })}
                </p>
                <Field label={t("reviewDiffCommentLabel")}>
                  {control => (
                    <Textarea
                      {...control}
                      autoFocus
                      rows={3}
                      value={draftBody}
                      placeholder={t("reviewDiffCommentPlaceholder")}
                      onChange={event => setDraftBody(event.target.value)}
                    />
                  )}
                </Field>
                {createComment.isError && (
                  <Callout tone="warning" role="alert">
                    {errorMessage(createComment.error)}
                  </Callout>
                )}
                <div className="flex flex-wrap items-center gap-2">
                  <Button
                    type="submit"
                    size="sm"
                    disabled={!draftBody.trim()}
                    loading={createComment.isPending}
                  >
                    {t("reviewDiffCommentSubmit")}
                  </Button>
                  <Button
                    variant="ghost"
                    size="sm"
                    disabled={createComment.isPending}
                    onClick={() => {
                      createComment.reset();
                      setDraftAnchor(null);
                      setDraftBody("");
                    }}
                  >
                    {t("cancel")}
                  </Button>
                </div>
              </form>
            </td>
          </tr>
        )}
      </Fragment>
    );
  });

  const unmatchedActiveComments = activeFileComments.filter(comment => !renderedCommentIds.has(comment.id));

  return (
    <section
      aria-label={t("reviewDiffTitle")}
      className="grid gap-3 rounded-control border border-divider bg-canvas/60 p-3"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <button
          type="button"
          aria-expanded={!collapsed}
          aria-label={t(collapsed ? "reviewDiffExpand" : "reviewDiffCollapse")}
          onClick={() => setCollapsed(prev => !prev)}
          className="inline-flex cursor-pointer flex-wrap items-center gap-2 text-left focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action"
        >
          <span aria-hidden="true" className="text-caption text-muted">
            {collapsed ? "▸" : "▾"}
          </span>
          <span className="text-control font-semibold text-ink">{t("reviewDiffTitle")}</span>
          <Badge tone="neutral">{t("reviewDiffFileCount", { count: fileEntries.length })}</Badge>
          <span className="font-mono text-caption font-medium text-success-ink tabular-nums">
            {`+${totalAdditions}`}
          </span>
          <span className="font-mono text-caption font-medium text-danger-ink tabular-nums">
            {`-${totalDeletions}`}
          </span>
          {lineComments.length > 0 && (
            <Badge tone="info">{t("reviewDiffCommentCount", { count: lineComments.length })}</Badge>
          )}
        </button>

        {(diff.branchName || shaRange) && (
          <div className="flex flex-wrap items-center gap-1.5">
            {diff.branchName && (
              <Badge tone="neutral">
                <span className="font-mono">{diff.branchName}</span>
              </Badge>
            )}
            {shaRange && (
              <Badge tone="neutral">
                <span className="font-mono tabular-nums">{shaRange}</span>
              </Badge>
            )}
          </div>
        )}
      </div>

      {showLocalMerge && <LocalMergeCommand diff={diff} />}

      {!collapsed && (
        <div className="grid gap-2.5">
          {diff.secretRedacted && (
            <Callout tone="warning" role="status">
              {t("reviewDiffSecretRedacted")}
            </Callout>
          )}
          {diff.truncated && (
            <Callout tone="info" role="status">
              {t("reviewDiffTruncated")}
            </Callout>
          )}
          {deleteComment.isError && (
            <Callout tone="warning" role="alert">
              {errorMessage(deleteComment.error)}
            </Callout>
          )}

          {changedFiles && (
            <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
              <label className="inline-flex cursor-pointer items-center gap-2 text-caption text-ink">
                <Checkbox checked={onlyChangedFiles} onChange={event => setOnlyChangedFiles(event.currentTarget.checked)} />
                {t("reviewDiffOnlyChangedFiles")}
              </label>
              {filtered && hiddenCount > 0 && (
                <span className="text-dense text-muted" role="status">
                  {t("reviewDiffHiddenFiles", { count: hiddenCount })}
                </span>
              )}
            </div>
          )}
          {filtered && changedFiles.size === 0 && (
            <p className="text-caption text-muted">{t("reviewDiffNoRoundChanges")}</p>
          )}

          {visibleFiles.length > 0 && (
            <div
              role="tablist"
              aria-label={t("reviewDiffFileList")}
              className="flex flex-wrap gap-1.5"
            >
              {visibleFiles.map(entry => {
                const selected = entry.path === activeFile?.path;
                const fileCommentCount = commentCountsByFile.get(entry.path) ?? 0;
                return (
                  <button
                    key={entry.path}
                    type="button"
                    role="tab"
                    aria-selected={selected}
                    title={entry.path}
                    onClick={() => {
                      setSelectedFilePath(entry.path);
                      setDraftAnchor(null);
                      setDraftBody("");
                    }}
                    className={`inline-flex max-w-full cursor-pointer items-center gap-1.5 rounded-control border px-2 py-1 text-caption transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action ${
                      selected
                        ? "border-action bg-surface font-medium text-ink shadow-2xs"
                        : "border-divider bg-surface-subtle/50 text-muted hover:border-border-strong hover:text-ink"
                    }`}
                  >
                    <Badge tone={FILE_STATUS_TONES[entry.status]}>
                      {t(FILE_STATUS_LABELS[entry.status])}
                    </Badge>
                    <span className="truncate font-mono">{entry.path}</span>
                    <span className="font-mono text-dense text-success-ink tabular-nums">
                      {`+${entry.additions}`}
                    </span>
                    <span className="font-mono text-dense text-danger-ink tabular-nums">
                      {`-${entry.deletions}`}
                    </span>
                    {changedFiles?.has(entry.path) && (
                      <Badge tone="info">{t("reviewDiffChangedThisRound")}</Badge>
                    )}
                    {fileCommentCount > 0 && (
                      <Badge tone="info">{fileCommentCount}</Badge>
                    )}
                  </button>
                );
              })}
            </div>
          )}

          {removedFiles.size > 0 && (
            <div className="grid gap-1 text-caption text-muted">
              <p>{t("reviewDiffRemovedThisRound")}</p>
              <ul className="flex flex-wrap gap-1.5">
                {[...removedFiles].map(path => (
                  <li key={path} className="inline-flex max-w-full items-center gap-1.5 rounded-control border border-divider px-2 py-1">
                    <span className="truncate font-mono" title={path}>{path}</span>
                    <Badge tone="info">{t("reviewDiffChangedThisRound")}</Badge>
                  </li>
                ))}
              </ul>
            </div>
          )}

          {isPendingReview && canComment && activeFile && !activeFile.isBinary && (
            <p className="text-dense text-muted">{t("reviewDiffClickLineHint")}</p>
          )}

          {activeFile && (
            <div className="overflow-x-auto rounded-control border border-divider bg-surface">
              {activeFile.isBinary ? (
                <p className="px-3 py-4 text-center text-caption text-muted">
                  {t("reviewDiffBinaryFile")}
                </p>
              ) : activeFile.parsed && activeFile.parsed.lines.length > 0 ? (
                <table className="w-full border-collapse">
                  <thead className="sr-only">
                    <tr>
                      <th scope="col">{t("reviewDiffOldLineCol")}</th>
                      <th scope="col">{t("reviewDiffNewLineCol")}</th>
                      <th scope="col" />
                      <th scope="col">{t("reviewDiffCodeCol")}</th>
                    </tr>
                  </thead>
                  <tbody>{renderedRows}</tbody>
                </table>
              ) : (
                <p className="px-3 py-4 text-center text-caption text-muted">
                  {t("reviewDiffNoHunks")}
                </p>
              )}
            </div>
          )}

          {unmatchedActiveComments.length > 0 && (
            <div className="grid gap-2 border-t border-divider pt-2">
              <p className="text-caption font-medium text-muted">{t("reviewDiffUnmatchedComments")}</p>
              {unmatchedActiveComments.map(comment => (
                <LineCommentCard
                  key={comment.id}
                  comment={comment}
                  canDelete={canDeleteComment(comment)}
                  deleting={deletingCommentId === comment.id && deleteComment.isPending}
                  onDelete={() => handleDeleteComment(comment.id)}
                />
              ))}
            </div>
          )}
        </div>
      )}
    </section>
  );
}
