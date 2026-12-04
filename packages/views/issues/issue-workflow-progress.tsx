import { paths, projectQueryOptions, resolveIssueWorkflow, workflowsQueryOptions, type IssueDetail, type Status } from "@baton/core";
import { ColorSwatch, FlowchartIcon } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { statusLabel } from "../shared/status-label";
import { useWorkspaceIssueTypes } from "./use-issue-types";

export function IssueWorkflowProgress({ issue, statuses }: { issue: IssueDetail; statuses: readonly Status[] }) {
  const api = useApi();
  const { id, slug } = useWorkspace();
  const project = useQuery({ ...projectQueryOptions(api, id, issue.projectId ?? ""), enabled: !!issue.projectId });
  const workflows = useQuery(workflowsQueryOptions(api, id));
  const issueTypes = useWorkspaceIssueTypes().data?.issueTypes;
  const issueTypeKey = issue.issueTypeKey ?? "task";
  const resolved = resolveIssueWorkflow({ ...issue, issueTypeKey, project: project.data }, workflows.data?.workflows, issueTypes);
  const status = (key: string) => statusLabel(statuses.find(item => item.key === key) ?? key);
  const activeIssueType = issueTypes?.find(type => type.key === issueTypeKey);
  const activeWorkflow = resolved.workflowId
    ? workflows.data?.workflows.find(workflow => workflow.id === resolved.workflowId)
    : undefined;
  const typeWorkflow = activeWorkflow && activeIssueType?.workflowId === activeWorkflow.id ? activeWorkflow : undefined;
  const inheritedFromProject = issue.projectId && project.data && project.data.workflowId === activeWorkflow?.id;
  const visibleSteps = activeWorkflow
    ? [...activeWorkflow.steps]
      .sort((a, b) => a.position - b.position)
      .filter(step => step.statusKey !== "cancelled" || issue.statusKey === "cancelled")
    : [];

  return activeWorkflow ? (
      <div className="grid gap-2 rounded-control border border-divider/80 bg-surface-subtle/50 p-2.5">
        <div className="flex flex-wrap items-center justify-between gap-x-2 gap-y-1">
          <div className="flex min-w-0 flex-wrap items-center gap-1.5">
            <span className="text-[11px] font-medium text-muted">{t("workflowActiveLabel")}</span>
            <NavigationLink
              variant="title"
              href={paths.settingsWorkflow(slug, activeWorkflow.id)}
              className="inline-flex min-w-0 max-w-full items-center gap-1 rounded-full! bg-surface px-2 py-0.5 text-[11.5px] leading-4 font-medium ring-1 ring-divider transition-colors hover:bg-info-surface hover:text-info-ink! hover:ring-info-ink/30"
            >
              <span aria-hidden="true" className="inline-flex shrink-0 [&_svg]:size-3"><FlowchartIcon /></span>
              <span className="truncate">{activeWorkflow.name}</span>
            </NavigationLink>
          </div>
          <span className="text-[11px] text-muted">
            {typeWorkflow && activeIssueType ? t("workflowSourceIssueType", { name: activeIssueType.name })
              : inheritedFromProject ? t("workflowSourceProject", { project: project.data.name })
                : t("workflowSourceDefault")}
          </span>
        </div>
        {visibleSteps.length > 0 && (
          <ol aria-label={t("workflowStageProgress")} className="flex flex-wrap items-center gap-1">
            {visibleSteps.map((step, index) => {
              const stepStatus = statuses.find(item => item.key === step.statusKey);
              const isCurrent = step.statusKey === issue.statusKey;
              const hasHandoff = step.handler.type !== "none";
              return (
                <li key={step.statusKey} aria-current={isCurrent ? "step" : undefined} className="inline-flex max-w-full items-center gap-1">
                  {index > 0 && <span aria-hidden="true" className="text-[10px] text-muted/60">›</span>}
                  <span
                    className={`inline-flex max-w-full items-center gap-1 rounded-full border px-1.5 py-0.5 text-[11px] leading-4 ${
                      isCurrent
                        ? "border-info-ink/35 bg-info-surface font-semibold text-info-ink ring-1 ring-info-ink/20"
                        : "border-divider/80 bg-surface text-muted"
                    }`}
                  >
                    {stepStatus && <ColorSwatch color={stepStatus.color} className="size-1.5! border-0!" />}
                    <span className="wrap-anywhere">{status(step.statusKey)}</span>
                    {hasHandoff && (
                      <span
                        title={t("workflowStepHandoffTitle")}
                        className="inline-flex items-center gap-0.5 rounded-full bg-accent-surface px-1 text-[10px] leading-3.5 font-medium text-accent-ink"
                      >
                        <span aria-hidden="true" className="size-1 rounded-full bg-current" />
                        {t("workflowHandoffMarker")}
                      </span>
                    )}
                  </span>
                </li>
              );
            })}
          </ol>
        )}
      </div>

  ) : null;
}
