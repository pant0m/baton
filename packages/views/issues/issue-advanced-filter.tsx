"use client";

import {
  ISSUE_AGENT_STATUSES,
  ISSUE_ASSIGNEE_TYPES,
  ISSUE_DUE_FILTERS,
  ISSUE_PROJECT_STATUSES,
  ISSUE_READ_STATES,
  ISSUE_RELATIONS,
  encodeActorKey,
  type Agent,
  type IssueFilterRule,
  type IssueFilterRuleField,
  type IssueFilterRules,
  type LabelSummary,
  type Member,
  type ProjectListItem,
  type Squad,
} from "@baton/core";
import { Button, Input, Select } from "@baton/ui";
import { useState } from "react";
import { t, type MessageKey } from "../i18n";
import { issuePriorityLabel, priorities } from "../shared/issue-priority";

const FIELD_OPTIONS: readonly { field: IssueFilterRuleField; label: MessageKey }[] = [
  { field: "status_key", label: "issueFilterFacetStatus" },
  { field: "priority", label: "issueFilterFacetPriority" },
  { field: "assignee_type", label: "issueFilterFacetAssigneeType" },
  { field: "assignee", label: "issueFilterFacetAssignee" },
  { field: "agent_status", label: "issueFilterFacetAgentStatus" },
  { field: "read_state", label: "issueFilterFacetReadState" },
  { field: "subscribed", label: "issueFilterFacetSubscribed" },
  { field: "self_completed", label: "issueFilterFacetSelfCompleted" },
  { field: "relation", label: "issueFilterFacetRelation" },
  { field: "project_id", label: "issueFilterFacetProject" },
  { field: "project_status", label: "issueFilterFacetProjectStatus" },
  { field: "label_id", label: "issueFilterFacetLabel" },
  { field: "due", label: "issueFilterFacetDue" },
  { field: "creator", label: "issueFilterFacetCreator" },
  { field: "q", label: "issueSearch" },
];

export function IssueAdvancedFilter({
  rules,
  projects,
  members,
  agents,
  squads,
  labels,
  statusKeys,
  statusName,
  onApply,
  onClose,
}: {
  rules?: IssueFilterRules;
  projects: readonly ProjectListItem[];
  members: readonly Member[];
  agents?: readonly Agent[];
  squads?: readonly Squad[];
  labels: readonly LabelSummary[];
  statusKeys: readonly string[];
  statusName: (key: string) => string;
  onApply: (next: IssueFilterRules | undefined) => void;
  onClose: () => void;
}) {
  const [op, setOp] = useState<"and" | "or">(rules?.op ?? "and");
  const [conditions, setConditions] = useState<IssueFilterRule[]>(() =>
    rules?.conditions.length
      ? [...rules.conditions]
      : [{ field: "priority", op: "is", value: "urgent" }],
  );

  function valueOptionsFor(field: IssueFilterRuleField): { value: string; label: string }[] | null {
    switch (field) {
      case "status_key":
        return statusKeys.map(k => ({ value: k, label: statusName(k) }));
      case "priority":
        return priorities.map(p => ({ value: p, label: issuePriorityLabel(p) }));
      case "assignee_type":
        return ISSUE_ASSIGNEE_TYPES.map(v => ({
          value: v,
          label: t(v === "member" ? "issueAssigneeTypeMember" : v === "agent" ? "issueAssigneeTypeAgent" : v === "squad" ? "issueAssigneeTypeSquad" : "issueAssigneeTypeUnassigned"),
        }));
      case "agent_status":
        return ISSUE_AGENT_STATUSES.map(v => ({
          value: v,
          label: t(v === "running" ? "issueAgentStatusRunning" : v === "waiting" ? "issueAgentStatusWaiting" : v === "failed" ? "issueAgentStatusFailed" : "issueAgentStatusIdle"),
        }));
      case "read_state":
        return ISSUE_READ_STATES.map(v => ({
          value: v,
          label: t(v === "unread" ? "issueReadStateUnread" : "issueReadStateRead"),
        }));
      case "subscribed":
        return [
          { value: "true", label: t("issueSubscribedOnly") },
          { value: "false", label: t("issueSubscribeAction") },
        ];
      case "self_completed":
        return [
          { value: "true", label: t("issueSelfCompletedOnly") },
          { value: "false", label: t("issueNotSelfCompletedOnly") },
        ];
      case "relation":
        return ISSUE_RELATIONS.map(v => ({
          value: v,
          label: t(v === "blocking" ? "issueRelationBlocking" : v === "blocked" ? "issueRelationBlocked" : v === "has_subtasks" ? "issueRelationHasSubtasks" : "issueFilterRelationDuplicate"),
        }));
      case "project_id":
        return [
          { value: "none", label: t("issueNoProject") },
          ...projects.map(p => ({ value: p.id, label: p.name })),
        ];
      case "project_status":
        return ISSUE_PROJECT_STATUSES.map(v => ({
          value: v,
          label: t(v === "planned" ? "projectPlanned" : v === "in_progress" ? "projectInProgress" : v === "paused" ? "projectPaused" : v === "completed" ? "projectCompleted" : "projectCancelled"),
        }));
      case "label_id":
        return labels.map(l => ({ value: l.id, label: l.name }));
      case "due":
        return ISSUE_DUE_FILTERS.map(v => ({
          value: v,
          label: t(v === "overdue" ? "issueDueOverdue" : v === "today" ? "issueDueToday" : v === "week" ? "issueDueWeek" : "issueDueNone"),
        }));
      case "assignee":
        return [
          { value: "none", label: t("issueUnassigned") },
          ...members.map(m => ({ value: encodeActorKey("member", m.userId), label: m.name })),
          ...(agents ?? []).map(a => ({ value: encodeActorKey("agent", a.id), label: a.name })),
          ...(squads ?? []).map(s => ({ value: encodeActorKey("squad", s.id), label: s.name })),
        ];
      case "creator":
        return [
          ...members.map(m => ({ value: encodeActorKey("member", m.userId), label: m.name })),
          ...(agents ?? []).map(a => ({ value: encodeActorKey("agent", a.id), label: a.name })),
        ];
      case "q":
      case "type_key":
        return null;
    }
  }

  function defaultValueFor(field: IssueFilterRuleField): string {
    const opts = valueOptionsFor(field);
    return opts?.[0]?.value ?? "";
  }

  function updateCondition(idx: number, patch: Partial<IssueFilterRule>) {
    setConditions(prev => prev.map((item, i) => {
      if (i !== idx) return item;
      const next = { ...item, ...patch };
      if (patch.field && patch.field !== item.field && patch.value === undefined) {
        next.value = defaultValueFor(patch.field);
      }
      return next;
    }));
  }

  return (
    <div
      data-advanced-filter=""
      className="grid w-full gap-2.5 rounded-panel border border-divider bg-surface-subtle/55 p-3"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-control font-semibold text-ink">{t("issueAdvancedFilterTitle")}</span>
          <Select
            aria-label={t("issueAdvancedFilterTitle")}
            className="h-7! w-44 py-0! text-caption"
            value={op}
            onChange={event => setOp(event.currentTarget.value === "or" ? "or" : "and")}
          >
            <option value="and">{t("issueAdvancedFilterMatchAll")}</option>
            <option value="or">{t("issueAdvancedFilterMatchAny")}</option>
          </Select>
        </div>
        <Button variant="ghost" size="sm" onClick={onClose}>
          {t("issueFilterSwitchSimple")}
        </Button>
      </div>

      <div className="grid gap-2">
        {conditions.map((cond, idx) => {
          const opts = valueOptionsFor(cond.field);
          return (
            <div key={idx} className="flex flex-wrap items-center gap-2">
              <Select
                aria-label={`rule-field-${idx}`}
                className="h-7! w-32 py-0! text-control"
                value={cond.field}
                onChange={event => updateCondition(idx, { field: event.currentTarget.value as IssueFilterRuleField })}
              >
                {FIELD_OPTIONS.map(opt => (
                  <option key={opt.field} value={opt.field}>{t(opt.label)}</option>
                ))}
              </Select>
              <Select
                aria-label={`rule-op-${idx}`}
                className="h-7! w-24 py-0! text-control"
                value={cond.op}
                onChange={event => updateCondition(idx, { op: event.currentTarget.value === "is_not" ? "is_not" : "is" })}
              >
                <option value="is">{t("issueAdvancedFilterOpIs")}</option>
                <option value="is_not">{t("issueAdvancedFilterOpIsNot")}</option>
              </Select>
              {opts ? (
                <Select
                  aria-label={`rule-value-${idx}`}
                  className="h-7! min-w-36 flex-1 py-0! text-control"
                  value={cond.value}
                  onChange={event => updateCondition(idx, { value: event.currentTarget.value })}
                >
                  {opts.map(opt => (
                    <option key={opt.value} value={opt.value}>{opt.label}</option>
                  ))}
                </Select>
              ) : (
                <Input
                  aria-label={`rule-value-${idx}`}
                  className="h-7! min-w-36 flex-1"
                  value={cond.value}
                  onChange={event => updateCondition(idx, { value: event.currentTarget.value })}
                />
              )}
              <Button
                variant="ghost"
                size="sm"
                className="h-7! min-h-0! px-2!"
                onClick={() => setConditions(prev => prev.filter((_, i) => i !== idx))}
              >
                ×
              </Button>
            </div>
          );
        })}
      </div>

      <div className="flex flex-wrap items-center justify-between gap-2 pt-1">
        <Button
          variant="secondary"
          size="sm"
          disabled={conditions.length >= 20}
          onClick={() => setConditions(prev => [...prev, { field: "priority", op: "is", value: "high" }])}
        >
          + {t("issueAdvancedFilterAddRule")}
        </Button>
        <div className="flex items-center gap-2">
          <Button
            variant="ghost"
            size="sm"
            onClick={() => {
              onApply(undefined);
              onClose();
            }}
          >
            {t("issueAdvancedFilterClear")}
          </Button>
          <Button
            size="sm"
            onClick={() => {
              const valid = conditions.filter(c => c.value.trim() !== "");
              onApply(valid.length > 0 ? { op, conditions: valid } : undefined);
            }}
          >
            {t("issueAdvancedFilterApply")}
          </Button>
        </div>
      </div>
    </div>
  );
}
