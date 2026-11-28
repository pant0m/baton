"use client";

import {
  membersQueryOptions, paths, projectsQueryOptions, useCreateProjectMutation, type Member, type Project,
} from "@baton/core";
import { Avatar, Badge, Button, EmptyState, ProjectBoardIcon } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { format, t } from "../i18n";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { LoadFeedback } from "../settings/settings-controls";
import {
  ProjectDate, ProjectIcon, projectLeadLabel, ProjectProgressBar, projectStatusLabel, projectStatusTones,
} from "./project-display";
import { ProjectForm } from "./project-form";

export function ProjectsPage() {
  const workspace = useWorkspace();
  const api = useApi();
  const { push } = useNavigation();
  const projectsQuery = useQuery(projectsQueryOptions(api, workspace.id));
  const membersQuery = useQuery(membersQueryOptions(api, workspace.id));
  const create = useCreateProjectMutation(api, workspace.id);
  const [creating, setCreating] = useState(false);
  const projects = projectsQuery.data?.projects;
  const members = membersQuery.data?.members;
  const createButton = <Button disabled={!members} onClick={() => setCreating(true)}>{t("projectCreate")}</Button>;

  return (
    <section className="mx-auto grid max-w-5xl gap-5">
      <header className="flex flex-wrap items-center justify-between gap-3">
        <h1 className="text-title font-semibold tracking-tight">{t("projects")}</h1>
        {projects?.length !== 0 && createButton}
      </header>
      <LoadFeedback queries={[projectsQuery, membersQuery]} />
      {projectsQuery.data?.truncated && <p className="text-caption text-muted">{t("projectsTruncated")}</p>}
      {projects?.length === 0 && (
        <EmptyState icon={<ProjectBoardIcon />} title={t("projectEmptyTitle")} description={t("projectEmpty")} action={createButton} />
      )}
      {!!projects?.length && (
        <div className="overflow-x-auto rounded-panel border border-divider bg-surface shadow-(--shadow-card)">
          <table className="w-full text-left text-[13.5px]">
            <thead className="border-b border-divider bg-surface-subtle/60 text-caption text-muted">
              <tr>
                {(["projectName", "projectStatus", "projectLead", "projectProgress", "projectTargetDate"] as const).map(key => (
                  <th key={key} scope="col" className="px-4 py-2.5 font-medium whitespace-nowrap">{t(key)}</th>
                ))}
              </tr>
            </thead>
            <tbody className="divide-y divide-divider">
              {projects.map(project => (
                <tr key={project.id} className="transition-colors hover:bg-surface-subtle/50">
                  <th scope="row" className="px-4 py-2.5 font-medium wrap-anywhere">
                    <div className="flex items-center gap-2">
                      <ProjectIcon icon={project.icon} />
                      <NavigationLink variant="title" href={paths.project(workspace.slug, project.id)}>{project.name}</NavigationLink>
                    </div>
                  </th>
                  <td className="px-4 py-2.5 whitespace-nowrap">
                    <Badge tone={projectStatusTones[project.status]}>{projectStatusLabel(project.status)}</Badge>
                  </td>
                  <td className="px-4 py-2.5 wrap-anywhere">{members ? <ProjectLead lead={project.lead} members={members}
                    membersTruncated={membersQuery.data?.truncated} /> : null}</td>
                  <td className="px-4 py-2.5 text-caption whitespace-nowrap tabular-nums">
                    <div className="grid gap-1">
                      <ProjectProgressBar project={project} />
                      <span>{format(t("projectProgressValue"), project.progress)}</span>
                      {project.progress.cancelled !== 0 && <span className="text-muted">
                        {format(t("projectCancelledCount"), { count: project.progress.cancelled })}
                      </span>}
                    </div>
                  </td>
                  <td className="px-4 py-2.5 whitespace-nowrap tabular-nums text-muted"><ProjectDate value={project.targetDate} /></td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {creating && members && <ProjectForm members={members} pending={create.isPending} onClose={() => setCreating(false)}
        onSave={async input => {
          const project = await create.mutateAsync(input);
          push(paths.project(workspace.slug, project.id));
        }} />}
    </section>
  );
}

function ProjectLead({ lead, members, membersTruncated }: {
  lead: Project["lead"];
  members: readonly Member[];
  membersTruncated?: boolean;
}) {
  const label = projectLeadLabel(lead, members, membersTruncated);
  const member = lead?.type === "member" ? members.find(item => item.userId === lead.id) : undefined;
  if (!member) return label;
  return (
    <span className="flex items-center gap-2">
      <Avatar name={member.name} kind="member" size="xs" />
      <span className="wrap-anywhere">{label}</span>
    </span>
  );
}
