"use client";

import { membersQueryOptions, paths, projectsQueryOptions, useCreateProjectMutation } from "@baton/core";
import { Badge, Button } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { format, t } from "../i18n";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { LoadFeedback } from "../settings/settings-controls";
import { ProjectDate, ProjectIcon, projectLeadLabel, ProjectProgressBar, projectStatusLabel } from "./project-display";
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

  return (
    <section className="mx-auto grid max-w-5xl gap-6">
      <header className="flex flex-wrap items-center justify-between gap-4">
        <h1 className="text-title font-semibold tracking-tight">{t("projects")}</h1>
        <Button disabled={!members} onClick={() => setCreating(true)}>{t("projectCreate")}</Button>
      </header>
      <LoadFeedback queries={[projectsQuery, membersQuery]} />
      {projectsQuery.data?.truncated && <p className="text-caption text-muted">{t("projectsTruncated")}</p>}
      {projects?.length === 0 && <p className="rounded-panel border border-divider bg-surface p-6 text-muted">{t("projectEmpty")}</p>}
      {!!projects?.length && (
        <div className="overflow-x-auto rounded-panel border border-divider bg-surface">
          <table className="w-full text-left">
            <thead className="border-b border-divider text-caption text-muted">
              <tr>
                {(["projectName", "projectStatus", "projectLead", "projectProgress", "projectTargetDate"] as const).map(key => (
                  <th key={key} scope="col" className="px-4 py-3 font-medium whitespace-nowrap">{t(key)}</th>
                ))}
              </tr>
            </thead>
            <tbody className="divide-y divide-divider">
              {projects.map(project => (
                <tr key={project.id}>
                  <th scope="row" className="px-4 py-3 font-medium wrap-anywhere">
                    <div className="flex items-center gap-2">
                      <ProjectIcon icon={project.icon} />
                      <NavigationLink href={paths.project(workspace.slug, project.id)}>{project.name}</NavigationLink>
                    </div>
                  </th>
                  <td className="px-4 py-3 whitespace-nowrap"><Badge>{projectStatusLabel(project.status)}</Badge></td>
                  <td className="px-4 py-3 wrap-anywhere">{members ? projectLeadLabel(project.lead, members, membersQuery.data?.truncated) : null}</td>
                  <td className="px-4 py-3 text-caption whitespace-nowrap tabular-nums">
                    <div className="grid gap-1">
                      <ProjectProgressBar project={project} />
                      <span>{format(t("projectProgressValue"), project.progress)}</span>
                      {project.progress.cancelled !== 0 && <span className="text-muted">
                        {format(t("projectCancelledCount"), { count: project.progress.cancelled })}
                      </span>}
                    </div>
                  </td>
                  <td className="px-4 py-3 whitespace-nowrap tabular-nums"><ProjectDate value={project.targetDate} /></td>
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
