"use client";

import {
  ApiError,
  membersQueryOptions,
  paths,
  useDoc,
  useDocRevisions,
  useRollbackDocMutation,
  type Agent,
  type DocRevision,
  type Member,
} from "@baton/core";
import {
  Avatar,
  Badge,
  Button,
  Callout,
  ConfirmDialog,
  SegmentedControl,
} from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useEffect, useMemo, useState } from "react";
import { formatDateTimeShort, t, useLanguage } from "../i18n";
import { actorLabel } from "../issues/issue-display";
import { useApi } from "../platform/api-context";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { useWorkspaceAgents } from "../shared/actor-options";
import { errorMessage } from "../shared/error-message";
import { LoadFeedback } from "../shared/load-feedback";
import { diffLines } from "../shared/line-diff";
import { docRevisionSummary } from "./doc-dialogs";
import { DocNotFound } from "./doc-not-found";
import { DocReadonlyContent } from "./doc-readonly-content";

type PreviewMode = "rendered" | "diff";

function revisionContributorsLabel(
  revision: DocRevision,
  members: readonly Member[],
  membersTruncated: boolean | undefined,
  agents: readonly Agent[],
): string {
  const list = revision.contributors?.length
    ? revision.contributors
    : [{ type: revision.authorType, id: revision.authorId }];
  const seen = new Set<string>();
  const labels: string[] = [];
  for (const actor of list) {
    const key = `${actor.type}:${actor.id}`;
    if (seen.has(key)) continue;
    seen.add(key);
    labels.push(actorLabel(actor, members, membersTruncated, agents));
  }
  return labels.join(", ");
}

function RevisionProvenance({ revision, slug }: { revision: DocRevision; slug: string }) {
  const source = revision.source;
  if (!source) return null;
  const labelText = source.label
    ? t(
        source.kind === "discussion"
          ? "docHistorySourceComment"
          : source.kind === "issue"
            ? "docHistorySourceIssue"
            : "docHistorySourceChat",
        { label: source.label },
      )
    : t(
        source.kind === "discussion"
          ? "docSourceDiscussion"
          : source.kind === "issue"
            ? "docSourceIssue"
            : "docSourceChat",
      );

  if (!source.id) {
    return <span className="text-dense text-muted">{labelText}</span>;
  }
  let href = paths.chat(
    slug,
    source.id,
    revision.run_id ? { runId: revision.run_id } : undefined,
  );
  if (source.kind === "issue") href = paths.issue(slug, source.id);
  if (source.doc_id && source.thread_id) {
    href = `${paths.doc(slug, source.doc_id)}?thread=${encodeURIComponent(source.thread_id)}`;
  }
  return (
    <NavigationLink
      href={href}
      className="text-dense text-info-ink no-underline! hover:underline!"
      onClick={(e) => e.stopPropagation()}
    >
      {labelText}
    </NavigationLink>
  );
}

export function DocHistoryPage({ docId }: { docId: string }) {
  useLanguage();
  const api = useApi();
  const workspace = useWorkspace();
  const { push } = useNavigation();

  const docQuery = useDoc(api, workspace.id, docId);
  const revisionsQuery = useDocRevisions(api, workspace.id, docId);
  const membersQuery = useQuery(membersQueryOptions(api, workspace.id));
  const agentsQuery = useWorkspaceAgents();
  const rollbackDoc = useRollbackDocMutation(api, workspace.id);

  const members = membersQuery.data?.members ?? [];
  const agents = agentsQuery.data?.agents ?? [];

  const revisions = useMemo(
    () =>
      [...(revisionsQuery.data?.revisions ?? [])].sort(
        (a, b) => b.revision - a.revision,
      ),
    [revisionsQuery.data?.revisions],
  );

  const [selectedRevisionNum, setSelectedRevisionNum] = useState<number>();
  const [previewMode, setPreviewMode] = useState<PreviewMode>("rendered");
  const [confirmRestore, setConfirmRestore] = useState(false);

  useEffect(() => {
    if (revisions.length === 0) return;
    setSelectedRevisionNum((current) => {
      if (current !== undefined && revisions.some((r) => r.revision === current)) {
        return current;
      }
      return revisions[0]!.revision;
    });
  }, [revisions]);

  const doc = docQuery.data;
  const notFound =
    docQuery.error instanceof ApiError &&
    [401, 403, 404].includes(docQuery.error.status);

  const selected =
    revisions.find((rev) => rev.revision === selectedRevisionNum) ?? revisions[0];
  const isCurrent = Boolean(doc && selected && selected.revision === doc.revision);

  const diff = useMemo(() => {
    if (!doc || !selected || isCurrent) return [];
    return diffLines(selected.content, doc.content);
  }, [doc, isCurrent, selected]);

  if (notFound) {
    return <DocNotFound slug={workspace.slug} docId={docId} className="mx-auto max-w-[92rem]" />;
  }

  if (!doc) {
    return (
      <div className="mx-auto max-w-[92rem]">
        <LoadFeedback queries={[docQuery, revisionsQuery]} back={{ href: paths.docs(workspace.slug), label: t("docsBackToIndex") }} />
      </div>
    );
  }

  const selectedAuthor = selected
    ? revisionContributorsLabel(selected, members, membersQuery.data?.truncated, agents)
    : "";

  return (
    <div className="mx-auto grid max-w-[92rem] gap-4">
      <header className="flex flex-wrap items-center justify-between gap-2 rounded-panel border border-divider bg-surface px-4 py-3 text-caption sm:px-6">
        <nav
          aria-label={t("docHistoryPageTitle")}
          className="flex min-w-0 flex-wrap items-center gap-2 text-muted"
        >
          <NavigationLink href={paths.docs(workspace.slug)}>
            {t("navDocs")}
          </NavigationLink>
          <span aria-hidden="true">›</span>
          <NavigationLink
            href={paths.doc(workspace.slug, doc.id)}
            className="max-w-72 truncate"
          >
            {doc.title}
          </NavigationLink>
          <span aria-hidden="true">›</span>
          <span className="font-medium text-ink">{t("docHistoryBreadcrumb")}</span>
        </nav>
        <NavigationLink
          href={paths.doc(workspace.slug, doc.id)}
          className="inline-flex h-7 items-center rounded-control border border-divider bg-surface px-2.5 text-caption font-medium text-ink no-underline! hover:bg-surface-subtle"
        >
          {t("docHistoryBackToDoc")}
        </NavigationLink>
      </header>

      <LoadFeedback queries={[revisionsQuery]} />

      {revisions.length === 0 && revisionsQuery.isSuccess ? (
        <div className="rounded-panel border border-divider bg-surface p-8 text-center text-caption text-muted">
          {t("docHistoryEmpty")}
        </div>
      ) : (
        <div className="grid min-h-[calc(100dvh-11rem)] gap-4 lg:grid-cols-[20rem_minmax(0,1fr)]">
          <aside
            aria-label={t("docHistoryListLabel")}
            className="flex max-h-[calc(100dvh-11rem)] min-w-0 flex-col overflow-y-auto rounded-panel border border-divider bg-surface p-2.5 shadow-(--shadow-card)"
          >
            <ul className="grid gap-1.5">
              {revisions.map((rev) => {
                const revIsCurrent = rev.revision === doc.revision;
                const revSelected = selected?.revision === rev.revision;
                const authorName = revisionContributorsLabel(
                  rev,
                  members,
                  membersQuery.data?.truncated,
                  agents,
                );
                const actorAvatar =
                  rev.authorType === "agent"
                    ? agents.find((a) => a.id === rev.authorId)?.avatar
                    : members.find((m) => m.userId === rev.authorId)?.avatar;

                return (
                  <li
                    key={rev.id}
                    className={`grid gap-1.5 rounded-control border p-2.5 text-caption transition-colors ${
                      revSelected
                        ? "border-action bg-info-surface/40 shadow-xs"
                        : "border-divider/70 bg-surface-subtle/30 hover:border-border-strong hover:bg-surface-subtle/60"
                    }`}
                  >
                    <button
                      type="button"
                      aria-current={revSelected ? "true" : undefined}
                      onClick={() => setSelectedRevisionNum(rev.revision)}
                      className="grid w-full cursor-pointer gap-1.5 text-left"
                    >
                      <div className="flex flex-wrap items-center justify-between gap-1.5">
                        <div className="flex flex-wrap items-center gap-1.5">
                          <Badge tone={revIsCurrent ? "success" : "info"}>
                            {t("docRevisionBadge", { revision: rev.revision })}
                          </Badge>
                          {revIsCurrent && (
                            <Badge tone="neutral">
                              {t("docHistoryCurrentShortBadge")}
                            </Badge>
                          )}
                          {rev.group_revision && rev.group_revision !== rev.revision && (
                            <span className="text-dense text-muted">
                              {t("docGroupRange", {
                                first: rev.group_revision,
                                last: rev.revision,
                              })}
                            </span>
                          )}
                        </div>
                        <span className="text-dense text-muted">
                          {formatDateTimeShort(rev.createdAt)}
                        </span>
                      </div>

                      <div className="flex items-center gap-1.5 text-dense text-muted">
                        <Avatar
                          kind={rev.authorType === "agent" ? "agent" : "member"}
                          name={authorName}
                          avatar={actorAvatar}
                          seed={rev.authorId}
                          size="xs"
                        />
                        <span className="truncate font-medium text-ink/90">
                          {authorName}
                        </span>
                      </div>

                      <p className="text-caption text-ink wrap-anywhere">
                        {docRevisionSummary(rev, revisions)}
                      </p>
                    </button>

                    {rev.source && (
                      <div className="pt-0.5">
                        <RevisionProvenance revision={rev} slug={workspace.slug} />
                      </div>
                    )}
                  </li>
                );
              })}
            </ul>
          </aside>

          <section
            aria-label={t("docHistoryPreviewLabel")}
            className="flex min-w-0 flex-col rounded-panel border border-divider bg-surface shadow-(--shadow-card)"
          >
            {selected && (
              <>
                <div className="flex flex-wrap items-center justify-between gap-3 border-b border-divider px-5 py-3">
                  <div className="flex min-w-0 flex-wrap items-center gap-2 text-caption">
                    <Badge tone={isCurrent ? "success" : "info"}>
                      {t("docRevisionBadge", { revision: selected.revision })}
                    </Badge>
                    {isCurrent && (
                      <Badge tone="neutral">
                        {t("docHistoryCurrentShortBadge")}
                      </Badge>
                    )}
                    <span className="font-medium text-ink">{selectedAuthor}</span>
                    <span className="text-muted">·</span>
                    <span className="text-muted">
                      {formatDateTimeShort(selected.createdAt)}
                    </span>
                  </div>

                  <div className="flex flex-wrap items-center gap-2">
                    <SegmentedControl<PreviewMode>
                      size="sm"
                      label={t("docHistoryPreviewLabel")}
                      value={previewMode}
                      onChange={setPreviewMode}
                      options={[
                        { value: "rendered", label: t("docHistoryViewRendered") },
                        { value: "diff", label: t("docHistoryViewDiff") },
                      ]}
                    />
                    {!isCurrent && !doc.archivedAt && (
                      <Button
                        size="sm"
                        className="shrink-0"
                        loading={rollbackDoc.isPending}
                        onClick={() => {
                          rollbackDoc.reset();
                          setConfirmRestore(true);
                        }}
                      >
                        {t("docHistoryRestoreVersionAction")}
                      </Button>
                    )}
                  </div>
                </div>

                {rollbackDoc.isError && !confirmRestore && (
                  <div className="px-5 pt-3">
                    <Callout tone="warning" role="alert">
                      {errorMessage(rollbackDoc.error)}
                    </Callout>
                  </div>
                )}

                <div className="min-h-0 flex-1 overflow-y-auto px-6 py-5">
                  {previewMode === "rendered" ? (
                    <article className="mx-auto max-w-3xl">
                      <h1 className="mb-2 min-w-0 text-title font-semibold tracking-tight text-ink wrap-anywhere">
                        {selected.title}
                      </h1>
                      {selected.source && (
                        <div className="mb-4">
                          <RevisionProvenance revision={selected} slug={workspace.slug} />
                        </div>
                      )}
                      {!selected.source && <div className="mb-2" />}
                      <DocReadonlyContent
                        content={selected.content}
                        slug={workspace.slug}
                        members={members}
                        agents={agents}
                      />
                    </article>
                  ) : isCurrent ? (
                    <pre className="overflow-auto rounded-control border border-divider bg-canvas p-4 font-mono text-caption whitespace-pre-wrap wrap-anywhere text-ink">
                      {selected.content}
                    </pre>
                  ) : (
                    <div className="grid gap-2">
                      <h2 className="text-caption font-semibold text-muted">
                        {t("docHistoryDiffHeading", { current: doc.revision })}
                      </h2>
                      <div className="overflow-auto rounded-control border border-divider bg-canvas p-2 font-mono text-dense">
                        {diff.map((line, index) => (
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
                            {line.kind === "added"
                              ? `+ ${line.text}`
                              : line.kind === "removed"
                                ? `- ${line.text}`
                                : `  ${line.text}`}
                          </div>
                        ))}
                      </div>
                    </div>
                  )}
                </div>
              </>
            )}
          </section>
        </div>
      )}

      {confirmRestore && selected && (
        <ConfirmDialog
          title={t("docRollbackConfirmTitle", { revision: selected.revision })}
          cancelLabel={t("cancel")}
          pending={rollbackDoc.isPending}
          error={rollbackDoc.isError ? errorMessage(rollbackDoc.error) : undefined}
          onClose={() => {
            rollbackDoc.reset();
            setConfirmRestore(false);
          }}
          onConfirm={() => {
            void rollbackDoc.mutateAsync({
              id: doc.id,
              input: {
                targetRevision: selected.revision,
                expectedRevision: doc.revision,
              },
            }).then(() => {
              setConfirmRestore(false);
              push(paths.doc(workspace.slug, doc.id));
            }).catch(() => undefined);
          }}
        >
          {t("docRollbackConfirmBody", { revision: selected.revision })}
        </ConfirmDialog>
      )}
    </div>
  );
}
