"use client";

import { membersQueryOptions, type Member } from "@baton/core";
import {
  Avatar, Badge, Button, CloseIcon, ConfirmDialog, EmptyState, IconButton, PanelDialog, SegmentedControl,
  type BadgeTone,
} from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState, type ReactNode } from "react";
import { formatDateTimeShort, t, useLanguage, type MessageKey } from "../i18n";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { agentName, useWorkspaceAgents } from "./actor-options";
import { findById, findMember } from "./actor-directory";
import { errorMessage } from "./error-message";
import { LoadFeedback, type LoadQuery } from "./load-feedback";

export type RevisionEntry = {
  revision: number;
  sourceKind: string;
  createdByType: "member" | "agent" | "unknown";
  createdById: string;
  createdAt: string;
  contentSha256: string;
};

/** Compare a revision with the one before it, or show what restoring it would change in the current content. */
export type RevisionCompareMode = "previous" | "current";

const sourceLabels: Record<string, MessageKey> = {
  baseline: "revisionSourceBaseline",
  create: "revisionSourceCreate",
  update: "revisionSourceUpdate",
  import: "revisionSourceImport",
  refresh: "revisionSourceRefresh",
  rollback: "revisionSourceRollback",
};

const sourceTones: Record<string, BadgeTone> = {
  baseline: "neutral", create: "success", update: "info", import: "accent", refresh: "accent", rollback: "warning",
};

function RevisionSourceBadge({ kind }: { kind: string }) {
  return <Badge tone={sourceTones[kind] ?? "neutral"}>{t(sourceLabels[kind] ?? "revisionSourceUnknown")}</Badge>;
}

function useRevisionAuthors() {
  const api = useApi();
  const workspace = useWorkspace();
  const members = useQuery(membersQueryOptions(api, workspace.id));
  const agents = useWorkspaceAgents();
  return (entry: RevisionEntry): { name: string; kind: "member" | "agent"; avatar?: string } => {
    if (entry.createdByType === "agent") {
      return { name: agentName(entry.createdById, agents.data?.agents), kind: "agent",
        avatar: findById(agents.data?.agents, entry.createdById)?.avatar };
    }
    const member: Member | undefined = findMember(members.data?.members, entry.createdById);
    const missing = members.data?.truncated || !members.data ? "issueMemberUnavailable" : "issueFormerMember";
    return { name: member?.name ?? t(missing), kind: "member", avatar: member?.avatar };
  };
}

export type RevisionDetailProps<T extends RevisionEntry> = {
  entry: T;
  /** The revision before `entry`, absent for the first one. */
  previous?: T;
  mode: RevisionCompareMode;
};

/**
 * A two-pane history of a skill or agent: revisions newest first on the left, the selected revision's changes on
 * the right, and one-click restore for revisions that differ from the current content.
 */
export function RevisionHistoryDialog<T extends RevisionEntry>({
  label, subject, list, revisions, currentSha256, emptyText, canRestore, restoreBody, onRestore, renderDetail, onClose,
}: {
  label: string;
  subject: string;
  list: LoadQuery;
  revisions: readonly T[] | undefined;
  currentSha256: string | undefined;
  emptyText: string;
  canRestore: boolean;
  restoreBody: (entry: T) => ReactNode;
  /** Resolves once the restored content and the refreshed history are in the cache. */
  onRestore: (entry: T) => Promise<unknown>;
  renderDetail: (props: RevisionDetailProps<T>) => ReactNode;
  onClose: () => void;
}) {
  useLanguage();
  const authorOf = useRevisionAuthors();
  const [selected, setSelected] = useState<number>();
  const [mode, setMode] = useState<RevisionCompareMode>("previous");
  const [confirming, setConfirming] = useState<T>();
  const [restoring, setRestoring] = useState(false);
  const [restoreError, setRestoreError] = useState<string>();
  const entry = revisions?.find(item => item.revision === selected) ?? revisions?.[0];
  const previous = entry && revisions?.find(item => item.revision === entry.revision - 1);
  const isCurrent = (item: T) => item.contentSha256 === currentSha256;

  function closeConfirm() {
    if (restoring) return;
    setConfirming(undefined);
    setRestoreError(undefined);
  }

  function restore(target: T) {
    setRestoring(true);
    setRestoreError(undefined);
    void onRestore(target).then(() => {
      setConfirming(undefined);
      setSelected(undefined);
      setMode("previous");
    }).catch((cause: unknown) => {
      setRestoreError(errorMessage(cause));
    }).finally(() => setRestoring(false));
  }

  return (
    <PanelDialog label={label} onClose={onClose}>
      <div className="flex min-h-0 w-full flex-col md:flex-row">
        <aside
          aria-label={t("revisionListLabel")}
          className="flex max-h-60 shrink-0 flex-col border-b border-divider bg-chrome md:max-h-none md:w-72 md:border-r md:border-b-0"
        >
          <div className="grid gap-0.5 px-4 pt-4 pb-2">
            <h2 className="text-heading font-semibold tracking-tight text-ink">{label}</h2>
            <p className="truncate text-caption text-muted" title={subject}>{subject}</p>
          </div>
          <div className="min-h-0 flex-1 overflow-y-auto p-2">
            <LoadFeedback queries={[list]} />
            {revisions?.length === 0 && <EmptyState title={emptyText} className="py-6" />}
            <ul className="grid gap-1">
              {revisions?.map(item => {
                const author = authorOf(item);
                const active = item.revision === entry?.revision;
                return (
                  <li key={item.revision}>
                    <button
                      type="button"
                      aria-current={active ? "true" : undefined}
                      onClick={() => setSelected(item.revision)}
                      className={`grid w-full cursor-pointer gap-1 rounded-control px-2.5 py-2 text-left transition-colors motion-reduce:transition-none ${
                        active ? "bg-surface shadow-2xs ring-1 ring-divider" : "hover:bg-surface-subtle"
                      }`}
                    >
                      <span className="flex flex-wrap items-center gap-1.5">
                        <span className="font-mono text-control font-semibold text-ink tabular-nums">
                          {t("revisionNumber", { revision: item.revision })}
                        </span>
                        <RevisionSourceBadge kind={item.sourceKind} />
                        {isCurrent(item) && <Badge tone="success">{t("revisionCurrentBadge")}</Badge>}
                      </span>
                      <span className="flex min-w-0 items-center gap-1.5 text-caption text-muted">
                        <Avatar kind={author.kind} name={author.name} avatar={author.avatar} seed={item.createdById} size="xs" />
                        <span className="min-w-0 truncate text-ink">{author.name}</span>
                      </span>
                      <time dateTime={item.createdAt} className="text-dense text-muted">{formatDateTimeShort(item.createdAt)}</time>
                    </button>
                  </li>
                );
              })}
            </ul>
          </div>
        </aside>

        <div className="flex min-h-0 min-w-0 flex-1 flex-col">
          <header className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-b border-divider py-2 pr-2 pl-5">
            {entry ? (
              <div className="flex min-w-0 flex-wrap items-center gap-2 text-caption">
                <span className="font-mono text-control font-semibold text-ink tabular-nums">
                  {t("revisionNumber", { revision: entry.revision })}
                </span>
                <RevisionSourceBadge kind={entry.sourceKind} />
                <span className="text-muted">{formatDateTimeShort(entry.createdAt)}</span>
              </div>
            ) : <span />}
            <div className="flex flex-wrap items-center gap-2">
              {entry && (
                <SegmentedControl<RevisionCompareMode>
                  size="sm"
                  label={t("revisionCompareLabel")}
                  value={mode}
                  onChange={setMode}
                  options={[
                    { value: "previous", label: t("revisionCompareWithPrevious") },
                    { value: "current", label: t("revisionCompareWithCurrent") },
                  ]}
                />
              )}
              {entry && canRestore && !isCurrent(entry) && (
                <Button size="sm" variant="secondary" onClick={() => setConfirming(entry)}>
                  {t("revisionRestore")}
                </Button>
              )}
              <IconButton aria-label={t("close")} title={t("close")} onClick={onClose}>
                <CloseIcon />
              </IconButton>
            </div>
          </header>
          <div role="region" aria-label={t("revisionChangesLabel")} className="min-h-0 flex-1 overflow-y-auto p-5">
            {entry && (
              <div key={`${entry.revision}:${mode}`} className="grid min-w-0 gap-4">
                <p className="text-caption text-muted">
                  {mode === "current"
                    ? t("revisionCompareCurrentCaption", { revision: entry.revision })
                    : previous
                      ? t("revisionComparePreviousCaption", { previous: previous.revision, revision: entry.revision })
                      : t("revisionCompareFirstCaption")}
                </p>
                {renderDetail({ entry, previous, mode })}
              </div>
            )}
          </div>
        </div>
      </div>
      {confirming && (
        <ConfirmDialog
          title={t("revisionRestoreConfirmTitle", { revision: confirming.revision })}
          confirmLabel={t("revisionRestore")}
          cancelLabel={t("cancel")}
          pending={restoring}
          error={restoreError}
          onClose={closeConfirm}
          onConfirm={() => restore(confirming)}
        >
          <div className="grid gap-2 text-muted">{restoreBody(confirming)}</div>
        </ConfirmDialog>
      )}
    </PanelDialog>
  );
}
