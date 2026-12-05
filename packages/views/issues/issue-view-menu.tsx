"use client";

import { usePublicServerUrl } from "../platform/desktop-bridge";
import {
  ApiError, invalidateIssueViews, issueViewSnapshot, paths, sameIssueViewSnapshot, savedIssueViewQueryOptions, savedIssueViewSnapshot,
  savedIssueViewsQueryOptions, upsertCachedIssueView, useCreateSavedIssueViewMutation, useDeleteSavedIssueViewMutation,
  useUpdateSavedIssueViewMutation, type IssueViewSnapshot, type SavedIssueView, type UnavailableIssueViewFilter,
} from "@baton/core";
import {
  Button, Callout, Checkbox, ConfirmDialog, Dialog, DialogBody, DialogFooter, DialogForm, Field, Input, Menu, useCopy,
} from "@baton/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState, type FormEvent, type ReactNode } from "react";
import { describeError, errorMessage, validationField } from "../shared/error-message";
import { t, type MessageKey } from "../i18n";
import { useIsGuest, useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { useNavigation } from "../platform/navigation";
import { useIssueView } from "../shared/issue-view-provider";

type Notice = { tone: "info" | "warning"; text: string };
type ViewDialog = { type: "save" } | { type: "rename"; view: SavedIssueView } | { type: "delete"; view: SavedIssueView };

const staleNames: Record<UnavailableIssueViewFilter, MessageKey> = {
  projectId: "viewStaleProject",
  assignee: "viewStaleAssignee",
  labelId: "viewStaleLabel",
  typeKey: "typeFilterStale",
  statusKey: "viewStaleStatus",
};

function writeError(cause: unknown): string {
  if (validationField(cause)?.startsWith("filters")) return t("viewFiltersRejected");
  return describeError(cause, { issue_view_limit: "viewLimit" });
}

/**
 * Saved views for one issue page: the issues page, or one project page when `projectId` is given.
 * Returns the toolbar menu and the notices and dialogs that belong below the toolbar.
 */
export function useIssueViewMenu(projectId: string | undefined, triggerClassName: string): {
  menu: ReactNode;
  feedback: ReactNode;
  activeView: SavedIssueView | undefined;
  leaveView: () => void;
} {
  const api = useApi();
  const { id: wsId, slug } = useWorkspace();
  const client = useQueryClient();
  const publicUrl = usePublicServerUrl();
  const navigation = useNavigation();
  const state = useIssueView(wsId);
  const { activeViews, applyView, setActiveView } = state;
  const snapshot = issueViewSnapshot(state, projectId);
  const activeId = projectId === undefined ? activeViews.workspace :
    Object.hasOwn(activeViews.projects, projectId) ? activeViews.projects[projectId] : undefined;
  const listOptions = savedIssueViewsQueryOptions(api, wsId, projectId);
  const guest = useIsGuest();
  const list = useQuery({ ...listOptions, enabled: !guest });
  const views = list.data?.views ?? [];
  const active = activeId === undefined ? undefined : views.find(view => view.id === activeId);
  const isModified = !!active && !sameIssueViewSnapshot(snapshot, active);
  const update = useUpdateSavedIssueViewMutation(api, wsId);
  const [notice, setNotice] = useState<Notice>();
  const { copy } = useCopy(null);
  const [dialog, setDialog] = useState<ViewDialog>();
  const prevActiveRef = useRef<{ id: string; view: SavedIssueView } | null>(null);

  function apply(view: SavedIssueView) {
    prevActiveRef.current = { id: view.id, view };
    applyView(projectId, {
      id: view.id,
      layout: view.layout,
      hiddenColumns: view.hiddenColumns,
      filters: view.filters,
      groupBy: view.groupBy,
      swimlaneBy: view.swimlaneBy,
      sortBy: view.sortBy,
      sortDir: view.sortDir,
      includeSubtasks: view.includeSubtasks,
      cardProperties: view.cardProperties,
    });
  }

  function open(view: SavedIssueView) {
    apply(view);
    setNotice(view.unavailableFilters.length === 0 ? undefined : {
      tone: "info",
      text: t("viewStaleFilters", {
        name: view.name, items: view.unavailableFilters.map(name => t(staleNames[name])).join(t("viewStaleSeparator")),
      }),
    });
  }

  // Reconcile the applied snapshot when the server mutates the active view (e.g. type rename/deletion) without clobbering dirty edits.
  useEffect(() => {
    if (!active) {
      prevActiveRef.current = null;
      return;
    }
    const prev = prevActiveRef.current;
    if (prev && prev.id === active.id && !sameIssueViewSnapshot(prev.view, active)) {
      const wasClean = sameIssueViewSnapshot(snapshot, prev.view);
      prevActiveRef.current = { id: active.id, view: active };
      if (wasClean) {
        applyView(projectId, {
          id: active.id,
          layout: active.layout,
          hiddenColumns: active.hiddenColumns,
          filters: active.filters,
          groupBy: active.groupBy,
          swimlaneBy: active.swimlaneBy,
          sortBy: active.sortBy,
          sortDir: active.sortDir,
          includeSubtasks: active.includeSubtasks,
          cardProperties: active.cardProperties,
        });
      }
      return;
    }
    prevActiveRef.current = { id: active.id, view: active };
  }, [active, applyView, projectId, snapshot]);

  // A view that was deleted or is no longer shared stops being selected. The filters on screen stay.
  const gone = activeId !== undefined && list.isSuccess && !list.isFetching && !active;
  useEffect(() => {
    if (gone) setActiveView(projectId, undefined);
  }, [gone, projectId, setActiveView]);

  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    return () => { mounted.current = false; };
  }, []);
  const linked = new URLSearchParams(navigation.search).get("view");
  const handledLink = useRef<string | null>(null);
  useEffect(() => {
    if (!linked || handledLink.current === linked) {
      if (!linked) handledLink.current = null;
      return;
    }
    handledLink.current = linked;
    const { pathname, search, replace } = navigation;
    void (async () => {
      let view: SavedIssueView | undefined;
      try {
        // Always ask the server: the owner may have stopped sharing since this browser last saw the view.
        view = await client.fetchQuery({ ...savedIssueViewQueryOptions(api, wsId, linked), staleTime: 0 });
      } catch (cause) {
        if (!mounted.current) return;
        if (!(cause instanceof ApiError) || cause.status !== 404) {
          // The link stays in the address so a reload can try again.
          setNotice({ tone: "warning", text: errorMessage(cause) });
          return;
        }
      }
      if (!mounted.current) return;
      if (view && view.projectId === (projectId ?? null)) {
        const opened = view;
        upsertCachedIssueView(client, wsId, projectId, opened);
        open(opened);
      } else {
        setNotice({ tone: "warning", text: t("viewUnavailable") });
        void invalidateIssueViews(client, wsId, projectId);
      }
      const rest = new URLSearchParams(search);
      rest.delete("view");
      const query = rest.toString();
      replace(query ? `${pathname}?${query}` : pathname);
    })();
  });

  async function saveChanges(view: SavedIssueView) {
    try {
      const nextSnapshot: IssueViewSnapshot = view.pinned !== undefined
        ? { ...snapshot, pinned: view.pinned }
        : snapshot;
      apply(await update.mutateAsync({ id: view.id, input: { snapshot: nextSnapshot } }));
      setNotice({ tone: "info", text: t("viewUpdated", { name: view.name }) });
    } catch (cause) {
      setNotice({ tone: "warning", text: writeError(cause) });
    }
  }

  async function togglePinned(view: SavedIssueView) {
    try {
      await update.mutateAsync({ id: view.id, input: { snapshot: savedIssueViewSnapshot(view, { pinned: !view.pinned }) } });
    } catch (cause) {
      setNotice({ tone: "warning", text: writeError(cause) });
    }
  }

  async function toggleShared(view: SavedIssueView) {
    try {
      await update.mutateAsync({ id: view.id, input: { shared: !view.shared } });
    } catch (cause) {
      setNotice({ tone: "warning", text: writeError(cause) });
    }
  }

  async function copyLink(view: SavedIssueView) {
    const url = `${publicUrl}${navigation.pathname}?view=${encodeURIComponent(view.id)}`;
    if (await copy(url)) {
      setNotice({ tone: "info", text: t(view.shared ? "viewLinkCopied" : "viewLinkCopiedPrivate", { name: view.name }) });
    } else {
      setNotice({ tone: "warning", text: t("viewLinkCopyFailed", { url }) });
    }
  }

  const choice = (view: SavedIssueView) => ({
    id: `view:${view.id}`, selected: view.id === active?.id, onSelect: () => open(view),
  });
  const current = t("viewCurrent");
  const saveAs = (label: MessageKey) => ({
    id: "action:save", group: current, label: t(label), onSelect: () => setDialog({ type: "save" }),
  });
  const items = [
    ...(list.isError ? [{ id: "action:retry", label: t("viewLoadFailed"), onSelect: () => { void list.refetch(); } }] : []),
    ...views.filter(view => view.mine).map(view => ({ ...choice(view), group: t("viewMine"), label: view.name })),
    ...views.filter(view => !view.mine).map(view => ({
      ...choice(view), group: t("viewShared"), label: t("viewSharedBy", { name: view.name, owner: view.owner.name }),
    })),
    ...(!active ? [saveAs("viewSave")] : active.mine ? [
      {
        id: "action:update", group: current, label: t("viewUpdate"), disabled: !isModified || update.isPending,
        onSelect: () => { void saveChanges(active); },
      },
      saveAs("viewSaveAsNew"),
      { id: "action:rename", group: current, label: t("viewRename"), onSelect: () => setDialog({ type: "rename", view: active }) },
      {
        id: "action:share", group: current, label: t("viewShare"), checked: active.shared, disabled: update.isPending,
        onSelect: () => { void toggleShared(active); },
      },
      ...(!projectId ? [{
        id: "action:pin", group: current, label: t("viewsPinToggle"), checked: Boolean(active.pinned), disabled: update.isPending,
        onSelect: () => { void togglePinned(active); },
      }] : []),
    ] : [saveAs("viewSaveAsMine")]),
    ...(active ? [
      { id: "action:copy", group: current, label: t("viewCopyLink"), disabled: !publicUrl, onSelect: () => { void copyLink(active); } },
      ...(active.mine ? [{
        id: "action:delete", group: current, label: t("viewDelete"), onSelect: () => setDialog({ type: "delete", view: active }),
      }] : []),
      { id: "action:leave", group: current, label: t("viewLeave"), onSelect: () => setActiveView(projectId, undefined) },
    ] : []),
    ...(!projectId ? [{
      id: "action:manage-all", group: t("viewManageGroup"), label: t("viewsManageAll"),
      onSelect: () => navigation.push(paths.views(slug)),
    }] : []),
  ];
  const label = !active ? t("viewMenu") :
    t(isModified ? "viewMenuModified" : "viewMenuActive", { name: active.name });
  const close = () => setDialog(undefined);

  return {
    activeView: active,
    leaveView: () => setActiveView(projectId, undefined),
    menu: guest ? null : <Menu label={label} triggerClassName={triggerClassName} panelClassName="end-0 w-64 max-h-[min(30rem,70dvh)]!" items={items} />,
    feedback: <>
      {notice && <Callout tone={notice.tone} role={notice.tone === "warning" ? "alert" : "status"}>
        <div className="flex flex-wrap items-center justify-between gap-2">
          <p className="min-w-0 wrap-anywhere">{notice.text}</p>
          <Button variant="ghost" size="sm" onClick={() => setNotice(undefined)}>{t("close")}</Button>
        </div>
      </Callout>}
      {dialog?.type === "save" && <ViewNameDialog projectId={projectId} snapshot={snapshot} onClose={close} onSaved={view => {
        apply(view);
        setNotice({ tone: "info", text: t("viewSaved", { name: view.name }) });
      }} />}
      {dialog?.type === "rename" && <ViewNameDialog view={dialog.view} onClose={close} />}
      {dialog?.type === "delete" && <DeleteViewDialog view={dialog.view} onClose={close} onDeleted={view => {
        if (view.id === activeId) setActiveView(projectId, undefined);
        setNotice({ tone: "info", text: t("viewDeleted", { name: view.name }) });
      }} />}
    </>,
  };
}

type NameErrors = { name?: string; submit?: string };

function nameErrors(cause: unknown): NameErrors {
  if (cause instanceof ApiError && cause.code === "issue_view_name_taken") return { name: t("viewNameTaken") };
  if (validationField(cause) === "name") return { name: t("viewNameInvalid") };
  return { submit: writeError(cause) };
}

/** Names a new view saved from `snapshot`, or renames `view` when one is given. */
function ViewNameDialog({ view, projectId, snapshot, onClose, onSaved }: {
  view?: SavedIssueView;
  projectId?: string;
  snapshot?: IssueViewSnapshot;
  onClose: () => void;
  onSaved?: (view: SavedIssueView) => void;
}) {
  const api = useApi();
  const { id: wsId } = useWorkspace();
  const create = useCreateSavedIssueViewMutation(api, wsId);
  const update = useUpdateSavedIssueViewMutation(api, wsId);
  const [name, setName] = useState(view?.name ?? "");
  const [shared, setShared] = useState(false);
  const [errors, setErrors] = useState<NameErrors>({});
  const pending = create.isPending || update.isPending;

  async function submit(event: FormEvent) {
    event.preventDefault();
    const trimmed = name.trim();
    if (!trimmed) {
      setErrors({ name: t("viewNameRequired") });
      return;
    }
    setErrors({});
    try {
      const saved = view ? await update.mutateAsync({ id: view.id, input: { name: trimmed } })
        : snapshot && await create.mutateAsync({ name: trimmed, projectId, shared, snapshot });
      if (saved) onSaved?.(saved);
      onClose();
    } catch (cause) {
      setErrors(nameErrors(cause));
    }
  }

  return (
    <Dialog title={t(view ? "viewRenameTitle" : "viewSaveTitle")} onClose={onClose} busy={pending}>
      <DialogForm noValidate onSubmit={event => { void submit(event); }}>
        <DialogBody><fieldset disabled={pending} className="grid min-w-0 gap-4">
          <Field label={t("viewName")} error={errors.name} hint={t("viewNameHint")}>
            {props => <Input {...props} autoFocus required maxLength={60} value={name} onChange={event => {
              setName(event.currentTarget.value);
              setErrors({});
            }} />}
          </Field>
          {!view && <div className="grid gap-1.5">
            <label className="flex items-center gap-2 font-medium">
              <Checkbox checked={shared} onChange={event => setShared(event.currentTarget.checked)} />
              {t("viewShare")}
            </label>
            <p className="text-caption text-muted">{t("viewShareHint")}</p>
          </div>}
        </fieldset></DialogBody>
        {errors.submit && <Callout tone="warning" role="alert">{errors.submit}</Callout>}
        <DialogFooter>
          <Button variant="ghost" disabled={pending} onClick={onClose}>{t("cancel")}</Button>
          <Button type="submit" loading={pending}>{t("save")}</Button>
        </DialogFooter>
      </DialogForm>
    </Dialog>
  );
}

function DeleteViewDialog({ view, onClose, onDeleted }: {
  view: SavedIssueView;
  onClose: () => void;
  onDeleted: (view: SavedIssueView) => void;
}) {
  const api = useApi();
  const { id: wsId } = useWorkspace();
  const remove = useDeleteSavedIssueViewMutation(api, wsId);
  return (
    <ConfirmDialog title={t("viewDeleteTitle")} cancelLabel={t("cancel")} onClose={onClose} pending={remove.isPending}
      error={remove.isError ? errorMessage(remove.error) : undefined}
      onConfirm={() => {
        void remove.mutateAsync(view.id).then(() => {
          onDeleted(view);
          onClose();
        }).catch(() => undefined);
      }}>
      <p>{t("viewDeleteConfirm", { name: view.name })}</p>
    </ConfirmDialog>
  );
}
