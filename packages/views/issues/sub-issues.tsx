import {
  ApiError, issueChildrenQueryOptions, paths, runsQueryOptions, subtaskGraphQueryOptions, useCreateIssueMutation,
  type Agent, type IssueDetail, type Member, type Status, type StatusCategory,
} from "@baton/core";
import { Avatar, Badge, Button, Field, Input, SegmentedControl, type BadgeTone } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useEffect, useId, useRef, useState } from "react";
import { findById, findMember } from "../shared/actor-directory";
import { errorMessage } from "../shared/error-message";
import { t } from "../i18n";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { LoadFeedback } from "../shared/load-feedback";
import { statusLabel } from "../shared/status-label";
import { actorLabel } from "./issue-display";
import { SubtaskDagSwimlane } from "./subtask-dag-swimlane";
import { CustomFieldControl, useWorkspaceIssueTypes } from "./use-issue-types";

const categoryTones: Record<StatusCategory, BadgeTone> = {
  unstarted: "neutral", started: "info", done: "success", closed: "neutral", unknown: "neutral",
};

export function SubIssues({ issue, statuses, members, membersTruncated, agents, createTrigger }: {
  issue: IssueDetail;
  statuses: readonly Status[];
  members: readonly Member[];
  membersTruncated?: boolean;
  agents?: readonly Agent[];
  createTrigger?: number;
}) {
  const api = useApi();
  const { id, slug } = useWorkspace();
  const heading = useId();
  const [viewMode, setViewMode] = useState<"list" | "dag">("list");
  const showDag = issue.subIssueCount > 0 && viewMode === "dag";
  const query = useQuery(issueChildrenQueryOptions(api, id, issue.id));
  const activeRuns = useQuery({
    ...runsQueryOptions(api, id, { status: "running" }),
    enabled: !showDag && Boolean(query.data?.issues.length),
  });
  const graphQuery = useQuery({
    ...subtaskGraphQueryOptions(api, id, issue.id),
    enabled: showDag,
  });
  const runningIssueIds = new Set(
    (activeRuns.data?.runs ?? []).flatMap(run => (run.issueId ? [run.issueId] : [])),
  );
  const create = useCreateIssueMutation(api, id);
  const issueTypesQuery = useWorkspaceIssueTypes();
  const taskType = issueTypesQuery.data?.issueTypes.find(item => item.key === "task");
  const requiredTaskFields = taskType?.fields.filter(field => field.required) ?? [];
  const [draft, setDraft] = useState<string>();
  const [invalid, setInvalid] = useState<string>();
  const [customFieldValues, setCustomFieldValues] = useState<Record<string, string>>({});
  const [customFieldErrors, setCustomFieldErrors] = useState<Record<string, string>>({});
  const lastCreateTrigger = useRef(createTrigger ?? 0);

  useEffect(() => {
    if (!createTrigger || createTrigger === lastCreateTrigger.current) return;
    lastCreateTrigger.current = createTrigger;
    setViewMode("list");
    setDraft(current => current ?? "");
    setInvalid(undefined);
  }, [createTrigger]);

  function resetQuickCreate() {
    setDraft(undefined);
    setInvalid(undefined);
    setCustomFieldValues({});
    setCustomFieldErrors({});
  }

  return <section aria-labelledby={heading} className="grid gap-3 border-t border-divider pt-5">
    <div className="flex flex-wrap items-center justify-between gap-2">
      <div className="flex items-baseline gap-3">
        <h2 id={heading} className="text-heading font-semibold tracking-tight">{t("issueChildren")}</h2>
        <span className="rounded-full bg-surface-subtle px-2 py-0.5 text-dense leading-4 font-medium tabular-nums text-muted ring-1 ring-inset ring-divider" aria-label={t("issueSubtaskProgress", {
          done: issue.subIssueDoneCount, total: issue.subIssueCount,
        })}>{issue.subIssueDoneCount}/{issue.subIssueCount}</span>
      </div>
      <div className="flex flex-wrap items-center gap-2">
        {issue.subIssueCount > 0 && (
          <SegmentedControl
            size="sm"
            label={t("subIssueViewMode")}
            value={viewMode}
            onChange={setViewMode}
            options={[
              { value: "list", label: t("subIssueViewList") },
              { value: "dag", label: t("subIssueViewDag") },
            ]}
          />
        )}
        {draft === undefined && <Button variant="secondary" size="sm" onClick={() => {
          create.reset();
          setInvalid(undefined);
          setCustomFieldValues({});
          setCustomFieldErrors({});
          setDraft("");
        }}>{t("issueNewChild")}</Button>}
      </div>
    </div>
    {showDag ? (
      <>
        <LoadFeedback queries={[graphQuery]} />
        {graphQuery.data && (
          <SubtaskDagSwimlane
            graph={graphQuery.data}
            statuses={statuses}
            members={members}
            membersTruncated={membersTruncated}
            agents={agents}
            slug={slug}
          />
        )}
      </>
    ) : (
      <>
        <LoadFeedback queries={[query]} />
        {query.data?.truncated && <p className="text-caption text-muted">{t("issueChildrenTruncated")}</p>}
        {query.data && (query.data.issues.length ? <ul className="divide-y divide-divider/80 overflow-hidden rounded-control border border-divider/80">
          {query.data.issues.map(child => {
            const status = statuses.find(item => item.key === child.statusKey);
            const assignee = child.assignee;
            const assigneeLabel = actorLabel(assignee, members, membersTruncated, agents);
            const assigneeAgent = assignee?.type === "agent" ? findById(agents, assignee.id) : undefined;
            const assigneeMember = assignee?.type === "member" ? findMember(members, assignee.id) : undefined;
            const isRunning = child.statusKey === "in_progress" || runningIssueIds.has(child.id);
            return <li key={child.id} className="flex min-w-0 flex-wrap items-center justify-between gap-x-4 gap-y-1 px-3 py-2 transition-colors hover:bg-surface-subtle/50">
              <div className="flex min-w-0 items-center gap-2">
                {isRunning && (
                  <span
                    data-sub-issue-running="true"
                    title={t("issueSubIssueRunning")}
                    aria-label={t("issueSubIssueRunning")}
                    className="relative inline-flex size-2 shrink-0"
                  >
                    <span aria-hidden="true" className="absolute inline-flex h-full w-full animate-ping rounded-full bg-info-ink opacity-75" />
                    <span aria-hidden="true" className="relative inline-flex size-2 rounded-full bg-info-ink" />
                  </span>
                )}
                <NavigationLink variant="title" href={paths.issue(slug, child.identifier)} className="min-w-0 text-[13.5px]">
                  <span className="me-2.5 font-mono text-caption font-normal tabular-nums text-muted">{child.identifier}</span>
                  <span className="wrap-anywhere">{child.title}</span>
                </NavigationLink>
              </div>
              <div className="flex flex-wrap items-center gap-2 text-caption text-muted">
                <Badge tone={categoryTones[status?.category ?? "unknown"]}>{statusLabel(status ?? child.statusKey)}</Badge>
                <div className="inline-flex min-w-0 items-center gap-1.5">
                  {assignee && assigneeLabel !== t("issueMemberUnavailable") && (
                    <Avatar
                      name={assigneeLabel}
                      size="xs"
                      kind={assignee.type === "agent" ? "agent" : assignee.type === "squad" ? "squad" : "member"}
                      avatar={assigneeAgent?.avatar ?? assigneeMember?.avatar}
                      seed={assignee.id}
                      isChiefOfStaff={assigneeAgent?.isChiefOfStaff}
                    />
                  )}
                  {assigneeLabel}
                </div>
              </div>
            </li>;
          })}
        </ul> : <p className="text-control text-muted">{t("issueChildrenEmpty")}</p>)}
      </>
    )}
    {draft !== undefined && <form className="grid gap-2" noValidate onSubmit={event => {
      event.preventDefault();
      const title = draft.trim();
      const titleInvalid = !title || [...title].length > 200;
      const nextFieldErrors: Record<string, string> = {};
      for (const field of requiredTaskFields) {
        if (!(customFieldValues[field.key] ?? "").trim()) {
          nextFieldErrors[field.key] = t("issueTypeCfgRequiredField", { name: field.name });
        }
      }
      if (titleInvalid || Object.keys(nextFieldErrors).length > 0) {
        setInvalid(titleInvalid ? t(!title ? "issueTitleRequired" : "issueTitleTooLong") : undefined);
        setCustomFieldErrors(nextFieldErrors);
        return;
      }
      setInvalid(undefined);
      setCustomFieldErrors({});
      const nonEmptyCustomFields: Record<string, string> = {};
      for (const field of requiredTaskFields) {
        const raw = customFieldValues[field.key] ?? "";
        if (raw.trim() !== "") nonEmptyCustomFields[field.key] = raw;
      }
      if (!create.isPending) {
        create.mutate(
          {
            title,
            parentId: issue.id,
            ...(Object.keys(nonEmptyCustomFields).length > 0 ? { customFields: nonEmptyCustomFields } : {}),
          },
          {
            onSuccess: resetQuickCreate,
            onError: cause => {
              if (cause instanceof ApiError && cause.code === "validation" && cause.field?.startsWith("custom_fields.")) {
                const fieldKey = cause.field.slice("custom_fields.".length);
                setCustomFieldErrors({ [fieldKey]: errorMessage(cause) });
              }
            },
          },
        );
      }
    }}>
      <Field label={t("issueNewChildTitle")} error={invalid ?? (create.isError && !(create.error instanceof ApiError && create.error.code === "validation" && create.error.field?.startsWith("custom_fields.")) ? errorMessage(create.error) : undefined)}>
        {props => <Input {...props} autoFocus value={draft} disabled={create.isPending} onChange={event => {
          setInvalid(undefined);
          create.reset();
          setDraft(event.target.value);
        }} />}
      </Field>
      {requiredTaskFields.length > 0 && (
        <div className="grid gap-2">
          {requiredTaskFields.map(field => (
            <CustomFieldControl
              key={field.key}
              field={field}
              required
              disabled={create.isPending}
              value={customFieldValues[field.key] ?? ""}
              error={customFieldErrors[field.key]}
              onChange={nextValue => {
                create.reset();
                setCustomFieldValues(prev => ({ ...prev, [field.key]: nextValue }));
                setCustomFieldErrors(prev => {
                  if (!prev[field.key]) return prev;
                  const copy = { ...prev };
                  delete copy[field.key];
                  return copy;
                });
              }}
            />
          ))}
        </div>
      )}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" size="sm" loading={create.isPending}>{t("issueCreate")}</Button>
        <Button variant="ghost" size="sm" disabled={create.isPending} onClick={resetQuickCreate}>{t("cancel")}</Button>
      </div>
    </form>}
  </section>;
}
