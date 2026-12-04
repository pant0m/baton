"use client";

import {
  membersQueryOptions, paths, projectsQueryOptions, refreshProjectResources, refreshWorkspaceRepositories,
  useCreateProjectMutation, workflowsQueryOptions, type Member, type Project,
} from "@baton/core";
import {
  Avatar, Badge, Button, Callout, DataTable, EmptyState, Icon, Input, Menu, ProjectBoardIcon, TableBody, TableCell, TableHead, TableHeaderCell,
  TableRow,
} from "@baton/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { t, useLanguage } from "../i18n";
import { useApi } from "../platform/api-context";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { findMember } from "../shared/actor-directory";
import { ChiefEmptyAction } from "../shared/chief-empty-action";
import { errorMessage } from "../shared/error-message";
import { LoadFeedback } from "../shared/load-feedback";
import {
  ProjectDate, ProjectIcon, projectLeadLabel, ProjectProgressBar, projectStatusLabel, projectStatusTones,
} from "./project-display";
import { ProjectForm } from "./project-form";
import { getProjectVisibility } from "./project-members-dialog";

export function ProjectsPage() {
  useLanguage();
  const workspace = useWorkspace();
  const api = useApi();
  const queryClient = useQueryClient();
  const { push, replace, pathname, search } = useNavigation();
  const projectsQuery = useQuery(projectsQueryOptions(api, workspace.id));
  const membersQuery = useQuery(membersQueryOptions(api, workspace.id));
  const workflowsQuery = useQuery(workflowsQueryOptions(api, workspace.id));
  const create = useCreateProjectMutation(api, workspace.id);
  const [creating, setCreating] = useState(false);
  const [searchQuery, setSearchQuery] = useState("");
  const [statusFilter, setStatusFilter] = useState("");
  const [linkingResource, setLinkingResource] = useState(false);
  const [resourceLinkError, setResourceLinkError] = useState<{
    projectId: string;
    projectName: string;
    message: string;
  }>();
  const projects = projectsQuery.data?.projects;
  const members = membersQuery.data?.members;
  const workflows = workflowsQuery.data?.workflows;

  useEffect(() => {
    if (!members || !workflows?.length) return;
    const params = new URLSearchParams(search);
    if (params.get("new") === "1") {
      setCreating(true);
      params.delete("new");
      const next = params.toString();
      replace(next ? `${pathname}?${next}` : pathname);
    }
  }, [members, pathname, replace, search, workflows]);

  const filteredProjects = projects?.filter(project => {
    if (statusFilter && project.status !== statusFilter) return false;
    const needle = searchQuery.trim().toLowerCase();
    if (needle && !project.name.toLowerCase().includes(needle)) return false;
    return true;
  });
  const createButton = <Button disabled={!members || !workflows?.length} onClick={() => {
    setResourceLinkError(undefined);
    setCreating(true);
  }}>{t("projectCreate")}</Button>;

  return (
    <section className="mx-auto grid max-w-5xl gap-5">
      <header className="flex flex-wrap items-center justify-between gap-3">
        <h1 className="text-title font-semibold tracking-tight">{t("projects")}</h1>
        {projects?.length !== 0 && createButton}
      </header>
      <LoadFeedback queries={[projectsQuery, membersQuery, workflowsQuery]} />
      {resourceLinkError && (
        <Callout tone="warning" role="alert">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span>{t("projectResourceLinkFailed", { name: resourceLinkError.projectName, error: resourceLinkError.message })}</span>
            <div className="flex flex-wrap items-center gap-2">
              <NavigationLink href={paths.project(workspace.slug, resourceLinkError.projectId)}>
                {t("projectOpenCreated")}
              </NavigationLink>
              <Button variant="ghost" size="sm" onClick={() => setResourceLinkError(undefined)}>
                {t("close")}
              </Button>
            </div>
          </div>
        </Callout>
      )}
      {projectsQuery.data?.truncated && <p className="text-caption text-muted">{t("projectsTruncated")}</p>}
      {projects?.length === 0 && (
        <EmptyState
          icon={<ProjectBoardIcon />}
          title={t("projectEmptyTitle")}
          description={t("projectEmpty")}
          action={(
            <div className="flex flex-wrap items-center justify-center gap-2">
              {createButton}
              <ChiefEmptyAction prompt={t("emptyAskChiefProjectPrompt")} />
            </div>
          )}
        />
      )}
      {!!projects?.length && (
        <div className="flex flex-wrap items-center gap-2">
          <div className="min-w-48 flex-1 sm:max-w-72">
            <Input
              type="search"
              className="h-8!"
              aria-label={t("projectSearchPlaceholder")}
              placeholder={t("projectSearchPlaceholder")}
              value={searchQuery}
              onChange={event => setSearchQuery(event.currentTarget.value)}
            />
          </div>
          <Menu
            label={statusFilter ? `${t("projectStatus")}: ${projectStatusLabel(statusFilter as Project["status"])}` : t("projectFilterAllStatuses")}
            triggerClassName="min-h-8! border border-divider bg-surface! px-2.5! text-control text-ink! shadow-xs hover:border-border-strong hover:bg-surface-subtle!"
            panelClassName="end-0 w-40"
            items={[
              { id: "all", label: t("projectFilterAllStatuses"), selected: statusFilter === "", onSelect: () => setStatusFilter("") },
              ...(["planned", "in_progress", "paused", "completed", "cancelled"] as const).map(st => ({
                id: st,
                label: projectStatusLabel(st),
                selected: statusFilter === st,
                onSelect: () => setStatusFilter(st),
              })),
            ]}
          />
        </div>
      )}
      {!!projects?.length && filteredProjects?.length === 0 && (
        <EmptyState
          icon={<ProjectBoardIcon />}
          title={t("projectFilterEmptyTitle")}
          description={t("projectFilterEmptyDesc")}
        />
      )}
      {!!filteredProjects?.length && (
        <DataTable>
          <TableHead>
            {(["projectName", "projectStatus", "projectLead", "projectProgress", "projectTargetDate"] as const).map(key => (
              <TableHeaderCell key={key}>{t(key)}</TableHeaderCell>
            ))}
          </TableHead>
          <TableBody>
            {filteredProjects.map(project => (
              <TableRow key={project.id}>
                <TableHeaderCell scope="row" className="wrap-anywhere">
                  <div className="flex flex-wrap items-center gap-2">
                    <ProjectIcon icon={project.icon} />
                    <NavigationLink variant="title" href={paths.project(workspace.slug, project.id)}>{project.name}</NavigationLink>
                    {getProjectVisibility(project as Project & { visibility?: string }) === "private" && (
                      <Badge tone="warning">
                        <Icon className="size-3 shrink-0">
                          <rect x="5" y="11" width="14" height="10" rx="2" />
                          <path d="M8 11V7a4 4 0 0 1 8 0v4" />
                        </Icon>
                        <span>{t("projectVisibilityPrivateBadge")}</span>
                      </Badge>
                    )}
                  </div>
                </TableHeaderCell>
                <TableCell className="whitespace-nowrap">
                  <Badge tone={projectStatusTones[project.status]}>{projectStatusLabel(project.status)}</Badge>
                </TableCell>
                <TableCell className="wrap-anywhere">{members ? <ProjectLead lead={project.lead} members={members}
                  membersTruncated={membersQuery.data?.truncated} /> : null}</TableCell>
                <TableCell className="text-caption whitespace-nowrap tabular-nums">
                  <div className="grid gap-1">
                    <ProjectProgressBar project={project} />
                    <span>{t("projectProgressValue", project.progress)}</span>
                    {project.progress.cancelled !== 0 && <span className="text-muted">
                      {t("projectCancelledCount", { count: project.progress.cancelled })}
                    </span>}
                  </div>
                </TableCell>
                <TableCell className="whitespace-nowrap tabular-nums text-muted"><ProjectDate value={project.targetDate} /></TableCell>
              </TableRow>
            ))}
          </TableBody>
        </DataTable>
      )}
      {creating && members && workflows && (
        <ProjectForm
          members={members}
          workflows={workflows}
          pending={create.isPending || linkingResource}
          onClose={() => setCreating(false)}
          onSave={async (input, initialResource) => {
            setResourceLinkError(undefined);
            const project = await create.mutateAsync(input);
            if (initialResource) {
              setLinkingResource(true);
              try {
                await api.addProjectResource(project.id, initialResource);
                await Promise.all([
                  refreshProjectResources(queryClient, workspace.id, project.id),
                  refreshWorkspaceRepositories(queryClient, workspace.id),
                ]);
              } catch (cause) {
                setResourceLinkError({
                  projectId: project.id,
                  projectName: project.name,
                  message: errorMessage(cause),
                });
                return;
              } finally {
                setLinkingResource(false);
              }
            }
            push(paths.project(workspace.slug, project.id));
          }}
        />
      )}
    </section>
  );
}

function ProjectLead({ lead, members, membersTruncated }: {
  lead: Project["lead"];
  members: readonly Member[];
  membersTruncated?: boolean;
}) {
  const label = projectLeadLabel(lead, members, membersTruncated);
  const member = lead?.type === "member" ? findMember(members, lead.id) : undefined;
  if (!member) return label;
  return (
    <span className="flex items-center gap-2">
      <Avatar name={member.name} kind="member" size="xs" avatar={member.avatar} seed={member.userId} />
      <span className="wrap-anywhere">{label}</span>
    </span>
  );
}
