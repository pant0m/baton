"use client";

import {
  ApiError,
  paths,
  savedIssueViewSnapshot,
  savedIssueViewsQueryOptions,
  useCreateSavedIssueViewMutation,
  useDeleteSavedIssueViewMutation,
  useUpdateSavedIssueViewMutation,
  type IssueView,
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
  IconButton,
  Input,
  Menu,
  MoreHorizontalIcon,
  PlusIcon,
  Select,
  StarIcon,
  TableBody,
  TableCell,
  TableHead,
  TableHeaderCell,
  TableRow,
  useCopy,
  type MenuItem,
} from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { t, useLanguage } from "../i18n";
import { useApi } from "../platform/api-context";
import { usePublicServerUrl } from "../platform/desktop-bridge";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { describeError, errorMessage, validationField } from "../shared/error-message";
import { LoadFeedback } from "../shared/load-feedback";
import { TasksShell } from "../shared/tasks-shell";
import { issuePriorityLabel, priorities } from "../shared/issue-priority";

type Notice = { tone: "info" | "warning"; text: string };

function writeError(cause: unknown): string {
  if (validationField(cause)?.startsWith("filters")) return t("viewFiltersRejected");
  return describeError(cause, { issue_view_limit: "viewLimit" });
}

function viewNameError(cause: unknown): { name?: string; submit?: string } {
  if (cause instanceof ApiError && cause.code === "issue_view_name_taken") return { name: t("viewNameTaken") };
  if (validationField(cause) === "name") return { name: t("viewNameInvalid") };
  return { submit: writeError(cause) };
}

function summarizeFilters(view: SavedIssueView): string {
  const parts: string[] = [];
  const f = view.filters;
  if (f.q) parts.push(`"${f.q}"`);
  if (f.priority) parts.push(`${t("issuePriority")}: ${issuePriorityLabel(f.priority)}`);
  if (f.priorities?.length) parts.push(`${t("issuePriority")}: ${f.priorities.map(issuePriorityLabel).join("/")}`);
  if (f.statusKey?.length) parts.push(`${t("issueStatus")}: ${f.statusKey.length}`);
  if (f.agentStatus) {
    const map = { running: t("issueAgentStatusRunning"), waiting: t("issueAgentStatusWaiting"), failed: t("issueAgentStatusFailed"), idle: t("issueAgentStatusIdle") };
    parts.push(`${t("issueFilterFacetAgentStatus")}: ${map[f.agentStatus]}`);
  }
  if (f.assigneeType) {
    const map = { member: t("issueAssigneeTypeMember"), agent: t("issueAssigneeTypeAgent"), squad: t("issueAssigneeTypeSquad"), unassigned: t("issueAssigneeTypeUnassigned") };
    parts.push(`${t("issueFilterFacetAssigneeType")}: ${map[f.assigneeType]}`);
  }
  if (f.subscribed) parts.push(t("issueSubscribedOnly"));
  if (f.readState) parts.push(t(f.readState === "unread" ? "issueReadStateUnread" : "issueReadStateRead"));
  if (f.due) {
    const map = { overdue: t("issueDueOverdue"), today: t("issueDueToday"), week: t("issueDueWeek"), none: t("issueDueNone") };
    parts.push(`${t("issueFilterFacetDue")}: ${map[f.due]}`);
  }
  if (f.relation) {
    const map = { blocking: t("issueRelationBlocking"), blocked: t("issueRelationBlocked"), has_subtasks: t("issueRelationHasSubtasks"), duplicate: t("issueFilterRelationDuplicate") };
    parts.push(map[f.relation]);
  }
  if (f.projectId === "none") parts.push(t("issueNoProject"));
  if (f.filterRules && f.filterRules.conditions.length > 0) parts.push(t("issueAdvancedFilterPill", { count: f.filterRules.conditions.length }));
  return parts.length > 0 ? parts.join(" · ") : t("viewsFilterSummaryEmpty");
}

export function ViewsDirectoryPage() {
  useLanguage();
  const api = useApi();
  const { id: wsId, slug } = useWorkspace();
  const { push } = useNavigation();
  const publicUrl = usePublicServerUrl();
  const { copy } = useCopy(null);
  const viewsQuery = useQuery(savedIssueViewsQueryOptions(api, wsId, undefined, { includeCounts: true }));
  const createView = useCreateSavedIssueViewMutation(api, wsId);
  const updateView = useUpdateSavedIssueViewMutation(api, wsId);
  const deleteView = useDeleteSavedIssueViewMutation(api, wsId);
  const [creating, setCreating] = useState(false);
  const [deleting, setDeleting] = useState<SavedIssueView | null>(null);
  const [renaming, setRenaming] = useState<SavedIssueView | null>(null);
  const [notice, setNotice] = useState<Notice>();
  const savedViews = viewsQuery.data?.views ?? [];

  const builtInViews = [
    { key: "all", name: t("issuePresetAll"), summary: t("viewsFilterSummaryEmpty"), href: paths.issues(slug) },
    { key: "mine", name: t("myIssues"), summary: t("issueAssignee"), href: paths.myIssues(slug) },
    { key: "running", name: t("issuePresetRunning"), summary: `${t("issueFilterFacetAgentStatus")}: ${t("issueAgentStatusRunning")}`, href: paths.issuesPreset(slug, "running") },
    { key: "subscribed", name: t("issuePresetSubscribed"), summary: t("issueSubscribedOnly"), href: paths.issuesPreset(slug, "subscribed") },
    { key: "unassigned_project", name: t("issuePresetUnassignedProject"), summary: t("issueNoProject"), href: paths.issuesPreset(slug, "unassigned_project") },
  ];

  function showError(cause: unknown) {
    setNotice({ tone: "warning", text: writeError(cause) });
  }

  async function togglePin(view: SavedIssueView) {
    setNotice(undefined);
    try {
      await updateView.mutateAsync({ id: view.id, input: { snapshot: savedIssueViewSnapshot(view, { pinned: !view.pinned }) } });
    } catch (cause) {
      showError(cause);
    }
  }

  async function toggleShared(view: SavedIssueView) {
    setNotice(undefined);
    try {
      await updateView.mutateAsync({ id: view.id, input: { shared: !view.shared } });
    } catch (cause) {
      showError(cause);
    }
  }

  async function duplicateView(view: SavedIssueView) {
    setNotice(undefined);
    const suffix = t("viewsDuplicateSuffix");
    const base = view.name.slice(0, Math.max(1, 60 - suffix.length));
    try {
      await createView.mutateAsync({ name: `${base}${suffix}`, shared: false, snapshot: savedIssueViewSnapshot(view, { pinned: false }) });
    } catch (cause) {
      showError(cause);
    }
  }

  async function copyViewLink(view: SavedIssueView) {
    const url = `${publicUrl}${paths.issues(slug)}?view=${encodeURIComponent(view.id)}`;
    if (await copy(url)) {
      setNotice({ tone: "info", text: t(view.shared ? "viewLinkCopied" : "viewLinkCopiedPrivate", { name: view.name }) });
    } else {
      setNotice({ tone: "warning", text: t("viewLinkCopyFailed", { url }) });
    }
  }

  function rowMenu(view: SavedIssueView): readonly MenuItem[] {
    return [
      ...(view.mine ? [
        { id: "rename", label: t("viewRename"), onSelect: () => setRenaming(view) },
        { id: "share", label: t("viewShare"), checked: view.shared, disabled: updateView.isPending, onSelect: () => { void toggleShared(view); } },
      ] : []),
      { id: "copy", label: t("viewCopyLink"), disabled: !publicUrl, onSelect: () => { void copyViewLink(view); } },
      { id: "duplicate", label: t("viewsDuplicate"), disabled: createView.isPending, onSelect: () => { void duplicateView(view); } },
      ...(view.mine ? [{ id: "delete", label: t("viewDelete"), onSelect: () => setDeleting(view) }] : []),
    ];
  }

  return (
    <TasksShell activeSection="views">
      <section className="mx-auto grid max-w-5xl gap-5">
        <header className="flex flex-wrap items-center justify-between gap-3">
          <h1 className="text-title font-semibold tracking-tight">{t("viewsDirectoryTitle")}</h1>
          <IconButton
            variant="secondary"
            aria-label={t("viewsNewButton")}
            title={t("viewsNewButton")}
            onClick={() => setCreating(true)}
          >
            <PlusIcon />
          </IconButton>
        </header>
        <LoadFeedback queries={[viewsQuery]} />
        {notice && (
          <Callout tone={notice.tone} role={notice.tone === "warning" ? "alert" : "status"}>
            <div className="flex flex-wrap items-center justify-between gap-2">
              <p className="min-w-0 wrap-anywhere">{notice.text}</p>
              <Button variant="ghost" size="sm" onClick={() => setNotice(undefined)}>{t("close")}</Button>
            </div>
          </Callout>
        )}
        <DataTable>
          <TableHead>
            <TableHeaderCell>{t("viewsColName")}</TableHeaderCell>
            <TableHeaderCell>{t("viewsColLocation")}</TableHeaderCell>
            <TableHeaderCell>{t("viewsColFilterSummary")}</TableHeaderCell>
            <TableHeaderCell>{t("viewsColScope")}</TableHeaderCell>
            <TableHeaderCell>{t("viewsColOwner")}</TableHeaderCell>
            <TableHeaderCell aria-label={t("viewsColPin")} className="w-10" />
            <TableHeaderCell aria-label={t("viewsColActions")} className="w-10" />
          </TableHead>
          <TableBody>
            {builtInViews.map(item => (
              <TableRow key={item.key}>
                <TableHeaderCell scope="row">
                  <NavigationLink variant="title" href={item.href}>{item.name}</NavigationLink>
                </TableHeaderCell>
                <TableCell className="whitespace-nowrap">{t("viewsLocationTasks")}</TableCell>
                <TableCell className="text-caption text-muted wrap-anywhere">{item.summary}</TableCell>
                <TableCell className="whitespace-nowrap">
                  <Badge tone="neutral">{t("viewsScopeBuiltIn")}</Badge>
                </TableCell>
                <TableCell className="whitespace-nowrap text-muted">{t("viewsOwnerBuiltIn")}</TableCell>
                <TableCell />
                <TableCell />
              </TableRow>
            ))}
            {savedViews.map(view => (
              <TableRow key={view.id}>
                <TableHeaderCell scope="row" className="wrap-anywhere">
                  <div className="flex flex-wrap items-center gap-2">
                    <NavigationLink variant="title" href={`${paths.issues(slug)}?view=${encodeURIComponent(view.id)}`}>
                      {view.name}
                    </NavigationLink>
                    {view.issueCount !== undefined && (
                      <span className="text-caption tabular-nums text-muted">
                        {t("viewsIssueCount", { count: view.issueCount })}
                      </span>
                    )}
                  </div>
                </TableHeaderCell>
                <TableCell className="whitespace-nowrap">{t("viewsLocationTasks")}</TableCell>
                <TableCell className="text-caption text-muted wrap-anywhere">{summarizeFilters(view)}</TableCell>
                <TableCell className="whitespace-nowrap">
                  <Badge tone={view.shared ? "info" : "neutral"}>
                    {t(view.shared ? "viewsScopeWorkspace" : "viewsScopePersonal")}
                  </Badge>
                </TableCell>
                <TableCell className="wrap-anywhere">{view.owner.name}</TableCell>
                <TableCell align="end">
                  {view.mine && (
                    <IconButton
                      size="sm"
                      aria-label={t(view.pinned ? "viewsUnpinToggle" : "viewsPinToggle")}
                      aria-pressed={Boolean(view.pinned)}
                      title={t(view.pinned ? "viewsUnpinToggle" : "viewsPinToggle")}
                      disabled={updateView.isPending}
                      onClick={() => { void togglePin(view); }}
                      className={view.pinned ? "text-warning-ink!" : "text-muted/60 hover:text-ink"}
                    >
                      <StarIcon filled={Boolean(view.pinned)} />
                    </IconButton>
                  )}
                </TableCell>
                <TableCell align="end">
                  <Menu
                    align="end"
                    label={t("viewsRowActions", { name: view.name })}
                    icon={<MoreHorizontalIcon />}
                    panelClassName="w-48"
                    items={rowMenu(view)}
                  />
                </TableCell>
              </TableRow>
            ))}
            {!viewsQuery.isPending && savedViews.length === 0 && (
              <TableRow>
                <TableCell colSpan={7} className="py-6 text-center text-control text-muted">
                  {t("viewsSavedEmpty")}
                </TableCell>
              </TableRow>
            )}
          </TableBody>
        </DataTable>

        {creating && (
          <NewViewDialog
            onClose={() => setCreating(false)}
            onCreated={created => {
              setCreating(false);
              push(`${paths.issues(slug)}?view=${encodeURIComponent(created.id)}`);
            }}
          />
        )}
        {renaming && <RenameViewDialog view={renaming} onClose={() => setRenaming(null)} />}
        {deleting && (
          <ConfirmDialog
            title={t("viewDeleteTitle")}
            cancelLabel={t("cancel")}
            pending={deleteView.isPending}
            error={deleteView.isError ? errorMessage(deleteView.error) : undefined}
            onClose={() => { deleteView.reset(); setDeleting(null); }}
            onConfirm={() => {
              void deleteView.mutateAsync(deleting.id).then(() => setDeleting(null)).catch(() => undefined);
            }}
          >
            <p>{t("viewDeleteConfirm", { name: deleting.name })}</p>
          </ConfirmDialog>
        )}
      </section>
    </TasksShell>
  );
}

function RenameViewDialog({ view, onClose }: { view: SavedIssueView; onClose: () => void }) {
  const api = useApi();
  const { id: wsId } = useWorkspace();
  const update = useUpdateSavedIssueViewMutation(api, wsId);
  const [name, setName] = useState(view.name);
  const [errors, setErrors] = useState<{ name?: string; submit?: string }>({});

  async function submit(event: FormEvent) {
    event.preventDefault();
    const next = name.trim();
    if (!next) {
      setErrors({ name: t("viewNameRequired") });
      return;
    }
    setErrors({});
    try {
      await update.mutateAsync({ id: view.id, input: { name: next } });
      onClose();
    } catch (cause) {
      setErrors(viewNameError(cause));
    }
  }

  return (
    <Dialog title={t("viewRenameTitle")} onClose={onClose} busy={update.isPending}>
      <DialogForm noValidate onSubmit={event => { void submit(event); }}>
        <DialogBody>
          <fieldset disabled={update.isPending} className="grid min-w-0 gap-4">
            <Field label={t("viewName")} error={errors.name} hint={t("viewNameHint")}>
              {props => (
                <Input
                  {...props}
                  autoFocus
                  required
                  maxLength={60}
                  value={name}
                  onChange={event => {
                    setName(event.currentTarget.value);
                    setErrors({});
                  }}
                />
              )}
            </Field>
          </fieldset>
        </DialogBody>
        {errors.submit && <Callout tone="warning" role="alert">{errors.submit}</Callout>}
        <DialogFooter>
          <Button variant="ghost" disabled={update.isPending} onClick={onClose}>{t("cancel")}</Button>
          <Button type="submit" loading={update.isPending}>{t("save")}</Button>
        </DialogFooter>
      </DialogForm>
    </Dialog>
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
  const [errors, setErrors] = useState<{ name?: string; submit?: string }>({});

  async function submit(event: FormEvent) {
    event.preventDefault();
    const trimmed = name.trim();
    if (!trimmed) {
      setErrors({ name: t("viewNameRequired") });
      return;
    }
    setErrors({});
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
      setErrors(viewNameError(cause));
    }
  }

  return (
    <Dialog title={t("viewsNewDialogTitle")} onClose={onClose} busy={create.isPending}>
      <DialogForm noValidate onSubmit={event => { void submit(event); }}>
        <DialogBody>
          <fieldset disabled={create.isPending} className="grid min-w-0 gap-4">
            <Field label={t("viewName")} error={errors.name} hint={t("viewNameHint")}>
              {props => (
                <Input
                  {...props}
                  autoFocus
                  required
                  maxLength={60}
                  value={name}
                  onChange={event => {
                    setName(event.currentTarget.value);
                    setErrors({});
                  }}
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
        {errors.submit && <Callout tone="warning" role="alert">{errors.submit}</Callout>}
        <DialogFooter>
          <Button variant="ghost" disabled={create.isPending} onClick={onClose}>{t("cancel")}</Button>
          <Button type="submit" loading={create.isPending}>{t("save")}</Button>
        </DialogFooter>
      </DialogForm>
    </Dialog>
  );
}
