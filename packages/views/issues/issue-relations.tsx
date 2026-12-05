import { ApiError, issueQueryOptions, paths, workspaceCodeSettingsQueryOptions, type IssueDetail, type Status } from "@baton/core";
import { Button, CloseIcon, Field, Menu, PlusIcon, PropertyRow } from "@baton/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useIsGuest, useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";
import { IssueDependenciesSection } from "./issue-dependencies";
import { IssueLookupInput } from "./issue-lookup-input";
import { IssuePullRequestsSection } from "./issue-pr-relations";
import { useFieldSave, type IssueSave } from "./issue-property-field";
import { SidebarSection } from "./issue-section";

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
      {parent.data ? (
        <div className="group/parent flex min-w-0 items-center gap-1">
          <NavigationLink
            variant="title"
            href={paths.issue(slug, parent.data.identifier)}
            title={t("issueParentOpen", { identifier: parent.data.identifier })}
            className="flex min-w-0 flex-1 items-baseline gap-1.5 rounded-control px-1.5 py-1.5 text-caption hover:bg-surface-subtle"
          >
            <span className="shrink-0 font-mono text-muted tabular-nums">{parent.data.identifier}</span>{" "}
            <span className="truncate text-ink">{parent.data.title}</span>
          </NavigationLink>
          {!editing && <button
            type="button"
            aria-label={t("issueClearParent")}
            title={t("issueClearParent")}
            disabled={field.pending}
            onClick={() => { void apply(null); }}
            className="inline-flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-control text-muted opacity-0 transition-opacity group-hover/parent:opacity-100 hover:bg-surface-subtle hover:text-ink focus-visible:opacity-100 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action disabled:opacity-40 [&_svg]:size-3"
          >
            <CloseIcon />
          </button>}
        </div>
      ) : <span className="block px-1.5 py-1.5 text-caption text-muted">{unavailable}</span>}
    </PropertyRow>}
    {editing && <form className="grid gap-1.5" onSubmit={event => {
      event.preventDefault();
      if (draft !== undefined) void apply(value);
    }} onBlur={event => {
      if (!event.currentTarget.contains(event.relatedTarget) && draft !== undefined && !field.pending) void apply(value);
    }}>
      <Field label={t("issueParent")} hint={field.pending ? t("saving") : undefined}>
        {props => (
          <IssueLookupInput
            {...props}
            autoFocus
            value={value}
            excludeIssueId={issue.id}
            placeholder={issue.parentId && !parent.data ? unavailable : undefined}
            disabled={field.pending}
            aria-busy={field.pending || undefined}
            onValueChange={next => {
              setDraft(next);
              field.setError(undefined);
            }}
            onPickIssue={picked => {
              setDraft(picked.identifier);
              void apply(picked.identifier);
            }}
          />
        )}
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
  // A guest may set the parent; dependencies, duplicates and pull requests are members' tools.
  const guest = useIsGuest();
  const codeSettings = useQuery({ ...workspaceCodeSettingsQueryOptions(api, id), enabled: !guest });
  const showPRs = !guest && codeSettings.data?.prSidebarEnabled !== false;
  const [editing, setEditing] = useState<Relation>();
  const [open, setOpen] = useState(true);
  const close = (relation: Relation | undefined) => setEditing(current => current === relation ? undefined : current);
  const startEditing = (relation: Relation) => {
    setOpen(true);
    setEditing(relation);
  };
  const options = [
    { id: "parent", label: t("issueParent"), onSelect: () => startEditing("parent") },
    ...(guest ? [] : [
      { id: "wait", label: t("issueRelationWait"), onSelect: () => startEditing("wait") },
      { id: "block", label: t("issueRelationBlock"), onSelect: () => startEditing("block") },
      { id: "duplicate", label: t("issueRelationDuplicate"), onSelect: () => startEditing("duplicate"), disabled: !!issue.duplicateOfId },
    ]),
    ...(showPRs ? [{ id: "pr", label: t("issuePrLinkButton"), onSelect: () => startEditing("pr") }] : []),
  ];
  const knownCount = (issue.parentId ? 1 : 0) + (issue.duplicateOfId ? 1 : 0) + (issue.duplicates?.length ?? 0) + issue.waitingCount;
  return (
    <SidebarSection
      title={t("issueRelations")}
      ariaLabel={t("issueRelations")}
      count={knownCount}
      open={open}
      onOpenChange={setOpen}
      actions={
        <Menu
          label={t("issueAddRelation")}
          items={options}
          align="end"
          triggerClassName="min-h-6 px-1.5 text-caption text-muted"
          icon={<PlusIcon />}
        />
      }
    >
      {(issue.parentId || editing === "parent") && <ParentRelation issue={issue} save={save} editing={editing === "parent"} onClose={() => close("parent")} />}
      <IssueDependenciesSection issue={issue} statuses={statuses}
        editing={editing === "wait" || editing === "block" || editing === "duplicate" ? editing : undefined} onClose={() => close(editing)} />
      <IssuePullRequestsSection issueId={issue.id} enabled={showPRs} adding={editing === "pr"} onClose={() => close("pr")} />
    </SidebarSection>
  );
}
