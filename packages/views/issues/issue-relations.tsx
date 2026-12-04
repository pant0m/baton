import { ApiError, issueQueryOptions, paths, workspaceCodeSettingsQueryOptions, type IssueDetail, type Status } from "@baton/core";
import { Button, Field, Input, Menu, PlusIcon, PropertyRow } from "@baton/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";
import { IssueDependenciesSection } from "./issue-dependencies";
import { IssuePullRequestsSection } from "./issue-pr-relations";
import { useFieldSave, type IssueSave } from "./issue-property-field";

type Relation = "parent" | "wait" | "block" | "duplicate" | "pr";

function ParentRelation({ issue, save, editing, onClose }: {
  issue: IssueDetail; save: IssueSave; editing: boolean; onClose: () => void;
}) {
  const api = useApi();
  const { id, slug } = useWorkspace();
  const cache = useQueryClient();
  const parent = useQuery({ ...issueQueryOptions(api, id, issue.parentId ?? ""), enabled: !!issue.parentId });
  const field = useFieldSave(cause =>
    cause instanceof ApiError && cause.status === 404 ? t("issueParentMissing") : errorMessage(cause));
  const [draft, setDraft] = useState<string>();
  const current = parent.data?.identifier ?? "";
  const unavailable = t(parent.isPending ? "loading" : "issueUnknownParent");
  const value = draft ?? current;

  async function apply(candidate: string | null) {
    const next = candidate?.trim();
    if (candidate !== null && (!next || next === current)) {
      setDraft(undefined);
      return;
    }
    const saved = await field.run(async () => {
      const parentId = next ? (await cache.fetchQuery(issueQueryOptions(api, id, next))).id : null;
      if (parentId !== issue.parentId) await save({ parentId });
    });
    setDraft(undefined);
    if (saved) onClose();
  }

  return <div className="grid gap-1">
    {issue.parentId && <PropertyRow label={t("issueParent")}>
      {parent.data ? <NavigationLink
        variant="title"
        href={paths.issue(slug, parent.data.identifier)}
        title={t("issueParentOpen", { identifier: parent.data.identifier })}
        className="flex min-w-0 items-baseline gap-1.5 rounded-control px-1.5 py-1.5 text-caption hover:bg-surface-subtle"
      >
        <span className="shrink-0 font-mono text-muted tabular-nums">{parent.data.identifier}</span>{" "}
        <span className="truncate text-ink">{parent.data.title}</span>
      </NavigationLink> : <span className="block px-1.5 py-1.5 text-caption text-muted">{unavailable}</span>}
    </PropertyRow>}
    {editing && <form className="grid gap-1.5" onSubmit={event => {
      event.preventDefault();
      if (draft !== undefined) void apply(value);
    }} onBlur={event => {
      if (!event.currentTarget.contains(event.relatedTarget) && draft !== undefined && !field.pending) void apply(value);
    }}>
      <Field label={t("issueParent")} hint={field.pending ? t("saving") : undefined}>
        {props => <Input {...props} autoFocus value={value} placeholder={issue.parentId && !parent.data ? unavailable : undefined}
          disabled={field.pending} aria-busy={field.pending || undefined} onChange={event => {
            setDraft(event.target.value);
            field.setError(undefined);
          }} />}
      </Field>
      <div className="flex flex-wrap gap-1">
        <Button type="submit" variant="secondary" size="sm" loading={field.pending}
          disabled={!value.trim() || value.trim() === current}>{t("issueSetParent")}</Button>
        {parent.data && <Button variant="ghost" size="sm" disabled={field.pending}
          onClick={() => { void apply(null); }}>{t("issueClearParent")}</Button>}
        <Button variant="ghost" size="sm" disabled={field.pending} onClick={() => {
          setDraft(undefined);
          field.setError(undefined);
          onClose();
        }}>{t("cancel")}</Button>
      </div>
    </form>}
    {field.error && <p role="alert" className="text-caption text-error">{field.error}</p>}
  </div>;
}

export function IssueRelations({ issue, statuses, save }: {
  issue: IssueDetail; statuses: readonly Status[]; save: IssueSave;
}) {
  const api = useApi();
  const { id } = useWorkspace();
  const codeSettings = useQuery(workspaceCodeSettingsQueryOptions(api, id));
  const showPRs = codeSettings.data?.prSidebarEnabled !== false;
  const [editing, setEditing] = useState<Relation>();
  const close = (relation: Relation | undefined) => setEditing(current => current === relation ? undefined : current);
  const options = [
    { id: "parent", label: t("issueParent"), onSelect: () => setEditing("parent") },
    { id: "wait", label: t("issueRelationWait"), onSelect: () => setEditing("wait") },
    { id: "block", label: t("issueRelationBlock"), onSelect: () => setEditing("block") },
    { id: "duplicate", label: t("issueRelationDuplicate"), onSelect: () => setEditing("duplicate"), disabled: !!issue.duplicateOfId },
    ...(showPRs ? [{ id: "pr", label: t("issuePrLinkButton"), onSelect: () => setEditing("pr") }] : []),
  ];
  return <section aria-label={t("issueRelations")} className="grid gap-2 border-t border-divider pt-2">
    {(issue.parentId || editing === "parent") && <ParentRelation issue={issue} save={save} editing={editing === "parent"} onClose={() => close("parent")} />}
    <IssueDependenciesSection issue={issue} statuses={statuses}
      editing={editing === "wait" || editing === "block" || editing === "duplicate" ? editing : undefined} onClose={() => close(editing)} />
    <IssuePullRequestsSection issueId={issue.id} enabled={showPRs} adding={editing === "pr"} onClose={() => close("pr")} />
    <Menu label={t("issueAddRelation")} items={options} align="end" triggerClassName="min-h-7 px-1.5 text-caption"
      icon={<span className="flex items-center gap-1.5"><PlusIcon />{t("issueAddRelation")}</span>} />
  </section>;
}
