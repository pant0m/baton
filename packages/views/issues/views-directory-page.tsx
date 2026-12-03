"use client";

import {
  paths,
  savedIssueViewsQueryOptions,
  useCreateSavedIssueViewMutation,
  useDeleteSavedIssueViewMutation,
  useUpdateSavedIssueViewMutation,
  type IssueView,
  type IssueViewSnapshot,
  type SavedIssueView,
} from "@baton/core";
import {
  Badge,
  Button,
  Callout,
  Checkbox,
  ConfirmDialog,
  DataTable,
  Dialog,
  DialogBody,
  DialogFooter,
  DialogForm,
  Field,
  Input,
  Select,
  TableBody,
  TableCell,
  TableHead,
  TableHeaderCell,
  TableRow,
} from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";
import { LoadFeedback } from "../shared/load-feedback";
import { issuePriorityLabel, priorities } from "./issue-priority";

function summarizeFilters(view: SavedIssueView): string {
  const parts: string[] = [];
  const f = view.filters;
  if (f.q) parts.push(`"${f.q}"`);
  if (f.priority) parts.push(`${t("issuePriority")}: ${issuePriorityLabel(f.priority)}`);
  if (f.priorities?.length) parts.push(`${t("issuePriority")}: ${f.priorities.map(issuePriorityLabel).join("/")}`);
  if (f.statusKey?.length) parts.push(`${t("issueStatus")}: ${f.statusKey.length}`);
  if (f.agentStatus) {
    const map = {
      running: t("issueAgentStatusRunning"),
      waiting: t("issueAgentStatusWaiting"),
      failed: t("issueAgentStatusFailed"),
      idle: t("issueAgentStatusIdle"),
    };
    parts.push(`${t("issueFilterFacetAgentStatus")}: ${map[f.agentStatus]}`);
  }
  if (f.assigneeType) {
    const map = {
      member: t("issueAssigneeTypeMember"),
      agent: t("issueAssigneeTypeAgent"),
      squad: t("issueAssigneeTypeSquad"),
      unassigned: t("issueAssigneeTypeUnassigned"),
    };
    parts.push(`${t("issueFilterFacetAssigneeType")}: ${map[f.assigneeType]}`);
  }
  if (f.subscribed) parts.push(t("issueSubscribedOnly"));
  if (f.readState) parts.push(t(f.readState === "unread" ? "issueReadStateUnread" : "issueReadStateRead"));
  if (f.due) {
    const map = {
      overdue: t("issueDueOverdue"),
      today: t("issueDueToday"),
      week: t("issueDueWeek"),
      none: t("issueDueNone"),
    };
    parts.push(`${t("issueFilterFacetDue")}: ${map[f.due]}`);
  }
  if (f.relation) {
    const map = {
      blocking: t("issueRelationBlocking"),
      blocked: t("issueRelationBlocked"),
      has_subtasks: t("issueRelationHasSubtasks"),
      duplicate: t("issueFilterRelationDuplicate"),
    };
    parts.push(map[f.relation]);
  }
  if (f.projectId === "none") parts.push(t("issueNoProject"));
  if (f.filterRules && f.filterRules.conditions.length > 0) {
    parts.push(t("issueAdvancedFilterPill", { count: f.filterRules.conditions.length }));
  }
  return parts.length > 0 ? parts.join(" · ") : t("viewsFilterSummaryEmpty");
}

function snapshotFromView(view: SavedIssueView, overrides?: Partial<IssueViewSnapshot>): IssueViewSnapshot {
  return {
    layout: view.layout,
    hiddenColumns: view.hiddenColumns,
    filters: view.filters,
    groupBy: view.groupBy,
    swimlaneBy: view.swimlaneBy,
    sortBy: view.sortBy,
    sortDir: view.sortDir,
    includeSubtasks: view.includeSubtasks,
    cardProperties: view.cardProperties,
    pinned: view.pinned,
    ...overrides,
  };
}

export function ViewsDirectoryPage() {
  const api = useApi();
  const { id: wsId, slug } = useWorkspace();
  const { push } = useNavigation();
  const viewsQuery = useQuery(savedIssueViewsQueryOptions(api, wsId, undefined, { includeCounts: true }));
  const createView = useCreateSavedIssueViewMutation(api, wsId);
  const updateView = useUpdateSavedIssueViewMutation(api, wsId);
  const deleteView = useDeleteSavedIssueViewMutation(api, wsId);

  const [creating, setCreating] = useState(false);
  const [deleting, setDeleting] = useState<SavedIssueView | null>(null);
  const [actionError, setActionError] = useState<string>();

  const savedViews = viewsQuery.data?.views ?? [];

  const builtInViews = [
    { key: "all", name: t("issuePresetAll"), summary: t("viewsFilterSummaryEmpty"), href: paths.issues(slug) },
    { key: "mine", name: t("myIssues"), summary: t("issueAssignee"), href: paths.myIssues(slug) },
    { key: "running", name: t("issuePresetRunning"), summary: `${t("issueFilterFacetAgentStatus")}: ${t("issueAgentStatusRunning")}`, href: paths.issuesPreset(slug, "running") },
    { key: "subscribed", name: t("issuePresetSubscribed"), summary: t("issueSubscribedOnly"), href: paths.issuesPreset(slug, "subscribed") },
    { key: "unassigned_project", name: t("issuePresetUnassignedProject"), summary: t("issueNoProject"), href: paths.issuesPreset(slug, "unassigned_project") },
  ];

  async function togglePin(view: SavedIssueView) {
    setActionError(undefined);
    try {
      await updateView.mutateAsync({
        id: view.id,
        input: { snapshot: snapshotFromView(view, { pinned: !view.pinned }) },
      });
    } catch (cause) {
      setActionError(errorMessage(cause));
    }
  }

  async function duplicateView(view: SavedIssueView) {
    setActionError(undefined);
    const suffix = t("viewsDuplicateSuffix");
    const base = view.name.slice(0, Math.max(1, 60 - suffix.length));
    try {
      await createView.mutateAsync({
        name: `${base}${suffix}`,
        shared: false,
        snapshot: snapshotFromView(view, { pinned: false }),
      });
    } catch (cause) {
      setActionError(errorMessage(cause));
    }
  }

  return (
    <section className="mx-auto grid max-w-5xl gap-6">
      <header className="flex flex-wrap items-start justify-between gap-3">
        <div className="grid gap-1">
          <h1 className="text-title font-semibold tracking-tight">{t("viewsDirectoryTitle")}</h1>
          <p className="text-control text-muted">{t("viewsDirectorySubtitle")}</p>
        </div>
        <Button onClick={() => setCreating(true)}>+ {t("viewsNewButton")}</Button>
      </header>

      <LoadFeedback queries={[viewsQuery]} />
      {actionError && (
        <Callout tone="warning" role="alert">
          <div className="flex items-center justify-between gap-2">
            <span>{actionError}</span>
            <Button variant="ghost" size="sm" onClick={() => setActionError(undefined)}>{t("close")}</Button>
          </div>
        </Callout>
      )}

      <div className="grid gap-2.5">
        <h2 className="text-heading font-semibold text-ink">{t("viewsBuiltInSection")}</h2>
        <DataTable>
          <TableHead>
            <TableHeaderCell>{t("viewsColName")}</TableHeaderCell>
            <TableHeaderCell>{t("viewsColFilterSummary")}</TableHeaderCell>
            <TableHeaderCell>{t("viewsColScope")}</TableHeaderCell>
          </TableHead>
          <TableBody>
            {builtInViews.map(item => (
              <TableRow key={item.key}>
                <TableHeaderCell scope="row">
                  <NavigationLink variant="title" href={item.href}>{item.name}</NavigationLink>
                </TableHeaderCell>
                <TableCell className="text-caption text-muted">{item.summary}</TableCell>
                <TableCell><Badge tone="info">{t("viewsScopeBuiltIn")}</Badge></TableCell>
              </TableRow>
            ))}
          </TableBody>
        </DataTable>
      </div>

      <div className="grid gap-2.5">
        <h2 className="text-heading font-semibold text-ink">{t("viewsSavedSection")}</h2>
        {savedViews.length === 0 ? (
          <p className="rounded-panel border border-dashed border-divider px-4 py-8 text-center text-control text-muted">
            {t("viewsSavedEmpty")}
          </p>
        ) : (
          <DataTable>
            <TableHead>
              <TableHeaderCell>{t("viewsColName")}</TableHeaderCell>
              <TableHeaderCell>{t("viewsColFilterSummary")}</TableHeaderCell>
              <TableHeaderCell>{t("viewsColScope")}</TableHeaderCell>
              <TableHeaderCell>{t("viewsColCount")}</TableHeaderCell>
              <TableHeaderCell>{t("viewsColActions")}</TableHeaderCell>
            </TableHead>
            <TableBody>
              {savedViews.map(view => (
                <TableRow key={view.id}>
                  <TableHeaderCell scope="row" className="wrap-anywhere">
                    <div className="flex items-center gap-2">
                      {view.mine && (
                        <button
                          type="button"
                          aria-label={t(view.pinned ? "viewsUnpinToggle" : "viewsPinToggle")}
                          title={t(view.pinned ? "viewsUnpinToggle" : "viewsPinToggle")}
                          aria-pressed={Boolean(view.pinned)}
                          disabled={updateView.isPending}
                          onClick={() => { void togglePin(view); }}
                          className={`cursor-pointer text-sm leading-none transition-colors ${view.pinned ? "text-warning-ink" : "text-muted/50 hover:text-ink"}`}
                        >
                          {view.pinned ? "★" : "☆"}
                        </button>
                      )}
                      <NavigationLink
                        variant="title"
                        href={`${paths.issues(slug)}?view=${encodeURIComponent(view.id)}`}
                      >
                        {view.name}
                      </NavigationLink>
                    </div>
                  </TableHeaderCell>
                  <TableCell className="text-caption text-muted wrap-anywhere">{summarizeFilters(view)}</TableCell>
                  <TableCell className="whitespace-nowrap">
                    <Badge tone={view.shared ? "info" : "neutral"}>
                      {t(view.shared ? "viewsScopeWorkspace" : "viewsScopePersonal")}
                    </Badge>
                  </TableCell>
                  <TableCell className="whitespace-nowrap font-mono text-caption tabular-nums text-muted">
                    {view.issueCount !== undefined ? view.issueCount : "—"}
                  </TableCell>
                  <TableCell className="whitespace-nowrap">
                    <div className="flex items-center gap-1">
                      <Button
                        variant="ghost"
                        size="sm"
                        disabled={createView.isPending}
                        onClick={() => { void duplicateView(view); }}
                      >
                        {t("viewsDuplicate")}
                      </Button>
                      {view.mine && (
                        <Button
                          variant="ghost"
                          size="sm"
                          className="text-danger-ink! hover:bg-danger-surface!"
                          onClick={() => setDeleting(view)}
                        >
                          {t("viewDeleteTitle")}
                        </Button>
                      )}
                    </div>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </DataTable>
        )}
      </div>

      {creating && (
        <NewViewDialog
          onClose={() => setCreating(false)}
          onCreated={created => {
            setCreating(false);
            push(`${paths.issues(slug)}?view=${encodeURIComponent(created.id)}`);
          }}
        />
      )}

      {deleting && (
        <ConfirmDialog
          title={t("viewDeleteTitle")}
          cancelLabel={t("cancel")}
          pending={deleteView.isPending}
          error={deleteView.isError ? errorMessage(deleteView.error) : undefined}
          onClose={() => { deleteView.reset(); setDeleting(null); }}
          onConfirm={() => {
            deleteView.mutate(deleting.id, { onSuccess: () => setDeleting(null) });
          }}
        >
          <p>{t("viewDeleteConfirm", { name: deleting.name })}</p>
        </ConfirmDialog>
      )}
    </section>
  );
}

function NewViewDialog({
  onClose,
  onCreated,
}: {
  onClose: () => void;
  onCreated: (view: SavedIssueView) => void;
}) {
  const api = useApi();
  const { id: wsId } = useWorkspace();
  const create = useCreateSavedIssueViewMutation(api, wsId);
  const [name, setName] = useState("");
  const [layout, setLayout] = useState<IssueView>("board");
  const [priority, setPriority] = useState<string>("");
  const [shared, setShared] = useState(false);
  const [pinned, setPinned] = useState(true);
  const [error, setError] = useState<string>();

  async function submit(event: FormEvent) {
    event.preventDefault();
    const trimmed = name.trim();
    if (!trimmed) {
      setError(t("viewNameRequired"));
      return;
    }
    setError(undefined);
    try {
      const selectedPriority = priorities.find(p => p === priority);
      const saved = await create.mutateAsync({
        name: trimmed,
        shared,
        snapshot: {
          layout,
          hiddenColumns: ["cancelled"],
          pinned,
          filters: {
            statusKey: [],
            ...(selectedPriority ? { priority: selectedPriority } : {}),
          },
        },
      });
      onCreated(saved);
    } catch (cause) {
      setError(errorMessage(cause));
    }
  }

  return (
    <Dialog title={t("viewsNewDialogTitle")} onClose={onClose} busy={create.isPending}>
      <DialogForm noValidate onSubmit={event => { void submit(event); }}>
        <DialogBody>
          <fieldset disabled={create.isPending} className="grid min-w-0 gap-4">
            <Field label={t("viewName")} error={error} hint={t("viewNameHint")}>
              {props => (
                <Input
                  {...props}
                  autoFocus
                  required
                  maxLength={60}
                  value={name}
                  onChange={event => { setName(event.currentTarget.value); setError(undefined); }}
                />
              )}
            </Field>
            <Field label={t("issueDisplayLayout")}>
              {props => (
                <Select {...props} value={layout} onChange={event => setLayout(event.currentTarget.value as IssueView)}>
                  <option value="board">{t("issueBoardView")}</option>
                  <option value="list">{t("issueListView")}</option>
                  <option value="table">{t("issueTableView")}</option>
                  <option value="swimlane">{t("issueSwimlaneView")}</option>
                  <option value="gantt">{t("issueGanttView")}</option>
                </Select>
              )}
            </Field>
            <Field label={t("issuePriority")}>
              {props => (
                <Select {...props} value={priority} onChange={event => setPriority(event.currentTarget.value)}>
                  <option value="">{t("issueAnyPriority")}</option>
                  {priorities.map(p => <option key={p} value={p}>{issuePriorityLabel(p)}</option>)}
                </Select>
              )}
            </Field>
            <label className="flex items-center gap-2 text-control font-medium">
              <Checkbox checked={shared} onChange={event => setShared(event.currentTarget.checked)} />
              <span>{t("viewShare")}</span>
            </label>
            <label className="flex items-center gap-2 text-control font-medium">
              <Checkbox checked={pinned} onChange={event => setPinned(event.currentTarget.checked)} />
              <span>{t("viewsPinToggle")}</span>
            </label>
          </fieldset>
        </DialogBody>
        <DialogFooter>
          <Button variant="ghost" disabled={create.isPending} onClick={onClose}>{t("cancel")}</Button>
          <Button type="submit" loading={create.isPending}>{t("save")}</Button>
        </DialogFooter>
      </DialogForm>
    </Dialog>
  );
}
