"use client";

import {
  ApiError, membersQueryOptions, paths, pinsQueryOptions, projectFoldersQueryOptions, projectQueryOptions,
  pluginText, publishedPluginPagesQueryOptions, projectSubscriptionQueryOptions, useArchiveProjectMutation, useCreatePinMutation, useDeletePinMutation,
  useDeleteProjectMutation, useProjectMembers, useRestoreProjectMutation, useSubscribeProjectMutation,
  useUnsubscribeProjectMutation, useUpdateProjectMutation, workflowsQueryOptions,
  type Project, type ProjectContents,
} from "@baton/core";
import { Badge, Button, Callout, ConfirmDialog, FlowchartIcon, Icon, Menu, MoreHorizontalIcon, useCopy } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { lazy, Suspense, useEffect, useId, useState, type ReactNode } from "react";
import { t, useLanguage } from "../i18n";
import { useApi } from "../platform/api-context";
import { useAuth } from "../platform/auth-context";
import { usePublicServerUrl } from "../platform/desktop-bridge";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { useIsGuest, useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";
import { LoadFeedback } from "../shared/load-feedback";
import { ProjectIcon } from "./project-display";
import { ProjectForm } from "./project-form";
import { ProjectInsightsPanel } from "./project-insights-panel";
import { canArchiveProject, canEditProject } from "./project-list-model";
import { getProjectVisibility, ProjectMembersDialog } from "./project-members-dialog";
import { ProjectOverviewTab } from "./project-overview-tab";
import { ProjectPropertiesPanel } from "./project-properties-panel";
import { ResourcesPanel } from "./resources-panel";

const ProjectDocsTab = lazy(() =>
  import("./project-docs-tab").then(({ ProjectDocsTab }) => ({ default: ProjectDocsTab })),
);
const ProjectActivityTab = lazy(() =>
  import("./project-activity-tab").then(({ ProjectActivityTab }) => ({ default: ProjectActivityTab })),
);

const PluginPageRoute = lazy(() =>
  import("../shared/plugin-page").then(({ PluginPageRoute }) => ({ default: PluginPageRoute })),
);
type ProjectTab = "tasks" | "overview" | "docs" | "activity" | `x/${string}/${string}`;
const extensionTab = (plugin: string, page: string): ProjectTab => `x/${plugin}/${page}`;

function parseProjectTab(search: string): ProjectTab | null {
  const value = new URLSearchParams(search).get("tab");
  if (value === "tasks" || value === "overview" || value === "docs" || value === "activity") return value;
  const [section, plugin, page, extra] = (value ?? "").split("/");
  if (section === "x" && plugin && page && extra === undefined) return extensionTab(plugin, page);
  return null;
}

export function ProjectPage({ id, board }: { id: string; board?: ReactNode }) {
  useLanguage();
  const workspace = useWorkspace();
  const api = useApi();
  const { push } = useNavigation();
  const remove = useDeleteProjectMutation(api, workspace.id);
  const [deletingId, setDeletingId] = useState<string>();
  const deleting = deletingId === id;
  const deleted = remove.variables?.id === id && remove.isSuccess;
  // Suspend the detail readers as soon as the user confirms, before mutation notifications.
  const query = useQuery({ ...projectQueryOptions(api, workspace.id, id), enabled: !deleting && !deleted });
  const notFound = query.error instanceof ApiError && query.error.status === 404;
  function confirmDelete(acknowledgement?: ProjectContents) {
    setDeletingId(id);
    void remove.mutateAsync({ id, acknowledgement }).then(
      () => push(paths.projects(workspace.slug)),
      () => setDeletingId(current => current === id ? undefined : current),
    );
  }

  return (
    <section className="grid min-w-0 gap-5">
      <div className="justify-self-start">
        <NavigationLink variant="title" className="text-caption text-muted! hover:text-ink!" href={paths.projects(workspace.slug)}>{t("projectBackToList")}</NavigationLink>
      </div>
      {!deleted && (notFound && !deleting ? <h1 className="text-title font-semibold tracking-tight">{t("projectNotFound")}</h1> : (
        <>
          {!query.data && <h1 className="text-title font-semibold tracking-tight">{t("projects")}</h1>}
          {!deleting && <LoadFeedback queries={[query]} />}
          {query.data && <ProjectContent key={`${workspace.id}:${id}`} project={query.data} board={board}
            remove={remove} deleting={deleting} onConfirmDelete={confirmDelete} />}
        </>
      ))}
    </section>
  );
}

function ProjectContent({ project, board, remove, deleting, onConfirmDelete }: {
  project: Project;
  board?: ReactNode;
  remove: ReturnType<typeof useDeleteProjectMutation>;
  deleting: boolean;
  onConfirmDelete: (acknowledgement?: ProjectContents) => void;
}) {
  const api = useApi();
  const workspace = useWorkspace();
  const { me } = useAuth();
  const publicUrl = usePublicServerUrl();
  const { copy } = useCopy(null);
  const { pathname, search, replace } = useNavigation();

  const members = useQuery(membersQueryOptions(api, workspace.id));
  const workflows = useQuery(workflowsQueryOptions(api, workspace.id));
  const foldersQuery = useQuery({ ...projectFoldersQueryOptions(api, workspace.id), enabled: !deleting, retry: false });
  const pinsQuery = useQuery({ ...pinsQueryOptions(api, workspace.id), enabled: !deleting, retry: false });
  const subscriptionQuery = useQuery({
    ...projectSubscriptionQueryOptions(api, workspace.id, project.id),
    enabled: !deleting,
    retry: false,
  });
  const update = useUpdateProjectMutation(api, workspace.id);
  const archive = useArchiveProjectMutation(api, workspace.id);
  const restore = useRestoreProjectMutation(api, workspace.id);
  const subscribe = useSubscribeProjectMutation(api, workspace.id);
  const unsubscribe = useUnsubscribeProjectMutation(api, workspace.id);
  const createPin = useCreatePinMutation(api, workspace.id);
  const deletePin = useDeletePinMutation(api, workspace.id);

  const [dialog, setDialog] = useState<"edit" | "delete" | "members">();
  const [activeTab, setActiveTab] = useState<ProjectTab>(() => parseProjectTab(search) ?? "tasks");
  const [actionNotice, setActionNotice] = useState<string>();
  const [actionError, setActionError] = useState<string>();
  // Component state on purpose: the panel reopens on the next visit.
  const [detailsOpen, setDetailsOpen] = useState(true);
  const detailsId = useId();

  useEffect(() => {
    setActiveTab(parseProjectTab(search) ?? "tasks");
  }, [search]);

  useEffect(() => {
    function handleKeyDown(event: KeyboardEvent) {
      if (event.defaultPrevented || event.isComposing || event.altKey || event.shiftKey) return;
      if (!(event.metaKey || event.ctrlKey) || event.key !== "/") return;
      if (document.querySelector("dialog[open]")) return;
      event.preventDefault();
      setDetailsOpen(open => !open);
    }
    window.addEventListener("keydown", handleKeyDown);
    return () => window.removeEventListener("keydown", handleKeyDown);
  }, []);

  function selectTab(next: ProjectTab) {
    setActiveTab(next);
    const params = new URLSearchParams(search);
    if (next === "tasks") params.delete("tab");
    else params.set("tab", next);
    const nextSearch = params.toString();
    replace(nextSearch ? `${pathname}?${nextSearch}` : pathname);
  }

  const canAdminister = workspace.role === "owner" || workspace.role === "admin";
  // Project resources point at members' machines and repositories.
  const guest = useIsGuest();
  const language = useLanguage();
  const published = useQuery({ ...publishedPluginPagesQueryOptions(api, workspace.id), enabled: !guest && !deleting });
  const extensionTabs = guest ? [] : (published.data?.plugins.flatMap(plugin => plugin.ui.pages.filter(page => page.mount === "project")
    .map(page => [extensionTab(plugin.id, page.id), pluginText(page.title, language)] as const)) ?? []);
  const [, pluginId, pageId] = activeTab.split("/");
  const canEdit = canEditProject(workspace.role);
  const canSwitch = canAdminister || (canEdit && project.lead?.type === "member" && project.lead.id === me.user.id);
  const canDelete = canAdminister || (canEdit && project.creator.type === "member" && project.creator.id === me.user.id);
  const canChangeLead = canSwitch || canDelete;
  const isPrivate = getProjectVisibility(project as Project & { visibility?: string }) === "private";
  const projectMembersQuery = useProjectMembers(api, workspace.id, project.id, {
    enabled: !deleting && isPrivate && !canChangeLead,
  });
  const canArchive = canArchiveProject(project, workspace.role, me.user.id, projectMembersQuery.data?.members);
  const close = () => setDialog(undefined);
  const activeWorkflow = workflows.data?.workflows.find(workflow => workflow.id === project.workflowId);

  const details = remove.variables?.id === project.id && remove.error instanceof ApiError ? remove.error.details : undefined;
  const retained = details && "tasks" in details ? details : undefined;
  const pinned = (pinsQuery.data?.pins ?? []).some(pin => pin.itemType === "project" && pin.itemId === project.id);
  const subscribed = subscriptionQuery.data?.subscribed ?? false;

  function copyProjectUrl(markdown = false) {
    const base = publicUrl ?? (typeof window !== "undefined" ? window.location.origin : "");
    const url = `${base}${paths.project(workspace.slug, project.id)}`;
    const text = markdown ? `[${project.name}](${url})` : url;
    void copy(text).then(ok => {
      if (ok) setActionNotice(t(markdown ? "projectMarkdownCopied" : "projectLinkCopied"));
    });
  }

  function togglePin() {
    if (pinned) {
      void deletePin.mutateAsync({ itemType: "project", itemId: project.id }).catch(() => {});
    } else {
      void createPin.mutateAsync({ itemType: "project", itemId: project.id }).catch(() => {});
    }
  }

  function handleArchive() {
    setActionError(undefined);
    void archive.mutateAsync({ id: project.id }).then(
      ({ pausedAutopilotIds }) => {
        setActionNotice(pausedAutopilotIds.length > 0
          ? t("projectArchivedPausedAutopilots", { count: pausedAutopilotIds.length })
          : t("projectArchivedNotice"));
      },
      cause => setActionError(errorMessage(cause)),
    );
  }

  function handleRestore() {
    setActionError(undefined);
    void restore.mutateAsync({ id: project.id }).then(
      () => setActionNotice(t("projectRestoredNotice")),
      cause => setActionError(errorMessage(cause)),
    );
  }

  function toggleSubscription() {
    setActionError(undefined);
    const work = subscribed
      ? unsubscribe.mutateAsync({ projectId: project.id })
      : subscribe.mutateAsync({ projectId: project.id });
    void work.catch(cause => setActionError(errorMessage(cause)));
  }

  return (
    <>
      <header className="flex flex-wrap items-start justify-between gap-3">
        <div className="flex min-w-0 flex-wrap items-center gap-2.5">
          <h1 className="flex min-w-0 items-center gap-2 text-title font-semibold tracking-tight wrap-anywhere">
            <ProjectIcon icon={project.icon} />
            <span className="min-w-0">{project.name}</span>
          </h1>
          {project.archivedAt && (
            <Badge tone="neutral">{t("archived")}</Badge>
          )}
          {isPrivate && (
            <Badge tone="warning">
              <Icon className="size-3 shrink-0">
                <rect x="5" y="11" width="14" height="10" rx="2" />
                <path d="M8 11V7a4 4 0 0 1 8 0v4" />
              </Icon>
              <span>{t("projectVisibilityPrivateBadge")}</span>
            </Badge>
          )}
          {activeWorkflow && (canEdit ? (
            <NavigationLink
              variant="title"
              href={paths.settingsWorkflow(workspace.slug, activeWorkflow.id)}
              className="inline-flex shrink-0 items-center gap-1.5 rounded-full! bg-surface-subtle px-2.5 py-0.5 text-caption font-medium text-muted! ring-1 ring-divider transition-colors hover:bg-info-surface hover:text-info-ink! hover:ring-info-ink/30"
            >
              <span aria-hidden="true" className="inline-flex shrink-0 [&_svg]:size-3.5"><FlowchartIcon /></span>
              <span>{t("workflowHeaderBadge", { name: activeWorkflow.name })}</span>
            </NavigationLink>
          ) : (
            <span className="inline-flex shrink-0 items-center gap-1.5 rounded-full bg-surface-subtle px-2.5 py-0.5 text-caption font-medium text-muted ring-1 ring-divider">
              <span aria-hidden="true" className="inline-flex shrink-0 [&_svg]:size-3.5"><FlowchartIcon /></span>
              <span>{t("workflowHeaderBadge", { name: activeWorkflow.name })}</span>
            </span>
          ))}
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Button
            variant={subscribed ? "secondary" : "ghost"}
            aria-pressed={subscribed}
            loading={subscribe.isPending || unsubscribe.isPending}
            disabled={subscriptionQuery.isPending}
            onClick={toggleSubscription}
          >
            <Icon className="size-3.5 shrink-0">
              <path d="M18 8a6 6 0 1 0-12 0c0 7-3 9-3 9h18s-3-2-3-9" />
              <path d="M13.73 21a2 2 0 0 1-3.46 0" />
            </Icon>
            <span>{t(subscribed ? "projectSubscribed" : "projectSubscribe")}</span>
            {subscriptionQuery.data && (
              <span className="rounded-full bg-surface-subtle px-1.5 py-0.25 text-dense tabular-nums text-muted ring-1 ring-divider/70">
                {subscriptionQuery.data.subscriberCount}
              </span>
            )}
          </Button>
          <Button variant="secondary" disabled={!members.data} onClick={() => setDialog("members")}>
            {t("projectManageAccess")}
          </Button>
          {canEdit && <Button variant="secondary" disabled={!members.data} onClick={() => setDialog("edit")}>{t("projectEdit")}</Button>}
          <Button variant="secondary" className="aria-expanded:border-border-strong aria-expanded:bg-surface-subtle" aria-expanded={detailsOpen}
            aria-controls={detailsOpen ? detailsId : undefined} onClick={() => setDetailsOpen(open => !open)}>
            {t("projectDetails")}
          </Button>
          <Menu
            label={t("projectRowActions")}
            icon={<MoreHorizontalIcon />}
            triggerClassName="size-8! border border-divider bg-surface! px-0! text-muted hover:border-border-strong hover:text-ink"
            panelClassName="end-0 w-48"
            items={[
              {
                id: "pin",
                label: t(pinned ? "projectActionUnpin" : "projectActionPin"),
                onSelect: togglePin,
              },
              {
                id: "copy-link",
                label: t("projectActionCopyLink"),
                separatorBefore: true,
                onSelect: () => copyProjectUrl(false),
              },
              {
                id: "copy-markdown",
                label: t("projectActionCopyMarkdown"),
                onSelect: () => copyProjectUrl(true),
              },
              {
                id: "open-new-tab",
                label: t("openInNewTab"),
                separatorBefore: true,
                onSelect: () => {
                  const path = paths.project(workspace.slug, project.id);
                  const base = publicUrl || (typeof window !== "undefined" ? window.location.origin : "");
                  window.open(base ? `${base}${path}` : path, "_blank", "noopener,noreferrer");
                },
              },
              ...(canArchive ? [project.archivedAt ? {
                id: "restore",
                label: t("projectRestore"),
                separatorBefore: true,
                onSelect: handleRestore,
              } : {
                id: "archive",
                label: t("projectArchive"),
                separatorBefore: true,
                onSelect: handleArchive,
              }] : []),
              ...(canDelete ? [{
                id: "delete",
                label: t("projectDelete"),
                danger: true,
                separatorBefore: true,
                onSelect: () => setDialog("delete"),
              }] : []),
            ]}
          />
        </div>
      </header>

      {project.archivedAt && (
        <Callout tone="warning" role="status">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span>{t("projectArchivedBanner")}</span>
            {canArchive && (
              <Button variant="secondary" size="sm" loading={restore.isPending} onClick={handleRestore}>
                {t("projectRestore")}
              </Button>
            )}
          </div>
        </Callout>
      )}
      {actionNotice && (
        <p role="status" className="justify-self-start rounded-control border border-divider bg-surface px-3 py-1.5 text-caption text-ink shadow-xs">
          {actionNotice}
        </p>
      )}
      {actionError && (
        <Callout tone="warning" role="alert">{actionError}</Callout>
      )}
      <LoadFeedback queries={[members]} />

      <div role="tablist" aria-label={project.name} className="flex flex-wrap items-center gap-1 border-b border-divider pb-1">
        {([
          ["tasks", t("projectTabTasks")],
          ["overview", t("projectTabOverview")],
          ["docs", t("projectTabDocs")],
          ["activity", t("projectTabActivity")],
          ...extensionTabs,
        ] as const).map(([tabKey, label]) => {
          const selected = activeTab === tabKey;
          return (
            <button
              key={tabKey}
              type="button"
              role="tab"
              aria-selected={selected}
              onClick={() => selectTab(tabKey)}
              className={`inline-flex cursor-pointer items-center gap-1.5 rounded-control px-3 py-1.5 text-control font-medium transition-colors ${
                selected
                  ? "bg-surface-subtle text-ink shadow-xs ring-1 ring-divider"
                  : "text-muted hover:bg-surface-subtle/60 hover:text-ink"
              }`}
            >
              <span>{label}</span>
              {tabKey === "tasks" && project.progress.total > 0 && (
                <span aria-hidden="true" className="rounded-full bg-surface px-1.5 py-0.25 text-dense tabular-nums text-muted ring-1 ring-divider/70">
                  {project.progress.total}
                </span>
              )}
            </button>
          );
        })}
      </div>

      <div className={`grid items-start gap-5 ${detailsOpen ? "lg:grid-cols-[minmax(0,1fr)_20rem]" : ""}`}>
        <div className="min-w-0">
          {activeTab === "tasks" && !deleting && board}
          {pluginId && pageId && <Suspense fallback={<LoadFeedback queries={[]} pending />}>
            <PluginPageRoute pluginId={pluginId} pageId={pageId} projectId={project.id} />
          </Suspense>}

          {activeTab === "overview" && (
            <ProjectOverviewTab
              project={project}
              deleting={deleting}
              showStatsSummary={!detailsOpen}
              canEdit={canEdit}
              onUpdate={input => update.mutateAsync({ id: project.id, input })}
            />
          )}

          {activeTab === "docs" && (
            <Suspense fallback={<LoadFeedback queries={[]} pending />}>
              <ProjectDocsTab projectId={project.id} />
            </Suspense>
          )}

          {activeTab === "activity" && (
            <Suspense fallback={<LoadFeedback queries={[]} pending />}>
              <ProjectActivityTab
                projectId={project.id}
                members={members.data?.members}
                membersTruncated={members.data?.truncated}
              />
            </Suspense>
          )}
        </div>

        {detailsOpen && (
          <aside id={detailsId} aria-label={t("projectDetails")} className="grid min-w-0 gap-4 transition-[opacity,transform,translate] duration-(--duration-sheet) ease-(--ease-sheet) starting:translate-x-2 starting:opacity-0 motion-reduce:transition-none">
            <ProjectPropertiesPanel
              project={project}
              workspaceSlug={workspace.slug}
              members={members.data?.members}
              membersTruncated={members.data?.truncated}
              folders={foldersQuery.data?.folders}
              activeWorkflow={activeWorkflow}
              canEdit={canEdit}
              canSwitch={canSwitch}
              canChangeLead={canChangeLead}
              showDescription={activeTab !== "overview"}
              pending={update.isPending}
              onUpdate={input => update.mutateAsync({ id: project.id, input })}
              onOpenAccess={() => setDialog("members")}
            />

            <ProjectInsightsPanel
              project={project}
              members={members.data?.members}
              membersTruncated={members.data?.truncated}
              deleting={deleting}
              showRecentActivity={activeTab !== "activity"}
              onFilterTasks={() => selectTab("tasks")}
              onViewAllActivity={() => selectTab("activity")}
            />

            {activeTab !== "overview" && !guest && <ResourcesPanel projectId={project.id} deleting={deleting} />}
          </aside>
        )}
      </div>

      {dialog === "edit" && members.data && <ProjectForm project={project} members={members.data.members}
        membersTruncated={members.data.truncated} canChangeLead={canChangeLead}
        pending={update.isPending} onClose={close} onSave={input => update.mutateAsync({ id: project.id, input })} />}
      {dialog === "members" && members.data && (
        <ProjectMembersDialog
          project={project}
          workspaceMembers={members.data.members}
          canManage={canChangeLead}
          updatingProject={update.isPending}
          onUpdateVisibility={visibility =>
            update.mutateAsync({
              id: project.id,
              input: { visibility },
            })}
          onClose={close}
        />
      )}
      {dialog === "delete" && canDelete && <ConfirmDialog title={t("projectConfirmDelete")} cancelLabel={t("cancel")} danger
        pending={deleting} error={remove.isError && !retained ? errorMessage(remove.error) : undefined}
        onClose={() => { remove.reset(); close(); }} onConfirm={() => onConfirmDelete(retained)}>
        <p className="text-muted">{retained ? t("projectDeleteVisibilityWarning", retained) : t("projectDeleteWarning")}</p>
      </ConfirmDialog>}
    </>
  );
}
