import { useId, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { issueDependenciesQueryOptions, paths, useIssueDependencyMutation, type Issue, type IssueDependencies, type Status } from "@baton/core";
import { Badge, Button, Field, Input, Menu } from "@baton/ui";
import { errorMessage } from "../shared/error-message";
import { t } from "../i18n";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { IssueHoverCard } from "../shared/issue-hover-card";
import { LoadFeedback } from "../shared/load-feedback";
import { statusLabel } from "../shared/status-label";
import { IssueDuplicateRelation } from "./issue-duplicate-relation";

export function IssueWaitingBadge({ issue }: { issue: Pick<Issue, "waitingCount" | "hasCancelledBlocker"> }) {
  if (!issue.waitingCount) return null;
  return <Badge tone={issue.hasCancelledBlocker ? "danger" : "warning"} className="shrink-0">
    {t("issueWaitingCount", { count: issue.waitingCount })}
  </Badge>;
}

export function IssueDependenciesSection({ issue, statuses }: { issue: Issue; statuses: readonly Status[] }) {
  const api = useApi();
  const { id, slug } = useWorkspace();
  const query = useQuery(issueDependenciesQueryOptions(api, id, issue.id));
  const change = useIssueDependencyMutation(api, id, issue.id);
  const [blocker, setBlocker] = useState("");
  const [mode, setMode] = useState<"wait" | "block" | "duplicate">("wait");
  const heading = useId();
  const blockingHeading = useId();

  function selectMode(next: typeof mode) {
    setMode(next);
    setBlocker("");
    change.reset();
  }

  function related(item: IssueDependencies["waitingOn"][number]) {
    return <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
      <IssueHoverCard identifier={item.identifier} slug={slug} statuses={statuses}>
        <NavigationLink variant="title" href={paths.issue(slug, item.identifier)} className="min-w-0 wrap-anywhere">
          <span className="font-mono text-caption text-muted">{item.identifier}</span>{" "}{item.title}
        </NavigationLink>
      </IssueHoverCard>
      <Badge tone="neutral">{statusLabel(statuses.find(status => status.key === item.statusKey) ?? item.statusKey)}</Badge>
    </div>;
  }

  return <section aria-labelledby={heading} className="grid min-w-0 gap-2 border-t border-divider pt-3">
    <div className="flex flex-wrap items-center justify-between gap-1.5">
      <h3 id={heading} className="font-medium">{t("issueDependencies")}</h3>
      <div className="flex flex-wrap items-center gap-1">
        <IssueWaitingBadge issue={issue} />
        <Menu label={t("issueRelationActions")} align="end" triggerClassName="min-h-7 px-2 py-1 text-caption"
          items={[
            { id: "wait", label: t("issueRelationWait"), onSelect: () => selectMode("wait") },
            { id: "block", label: t("issueRelationBlock"), onSelect: () => selectMode("block") },
            { id: "duplicate", label: t("issueRelationDuplicate"), disabled: !!issue.duplicateOfId, onSelect: () => selectMode("duplicate") },
          ]} />
      </div>
    </div>
    <LoadFeedback queries={[query]} />
    {!!query.data?.waitingOn.length && <ul className="grid gap-2">
      {query.data.waitingOn.map(item => <li key={item.id} className="grid min-w-0 gap-1">
        <div className="flex min-w-0 items-start justify-between gap-1">
          {related(item)}
          <Button variant="ghost" size="sm" disabled={change.isPending}
            aria-label={t("issueDependencyRemoveNamed", { issue: item.identifier })}
            onClick={() => change.mutate({ removeId: item.id })}>{t("issueDependencyRemove")}</Button>
        </div>
        {item.state === "cancelled" && <div className="text-caption text-muted">
          <Badge tone="danger">{t("issueDependencyCancelled")}</Badge>
          <p className="mt-1">{t("issueDependencyCancelledHelp")}</p>
        </div>}
      </li>)}
    </ul>}
    {mode !== "duplicate" && <form key={mode} className="grid gap-1.5" onSubmit={event => {
      event.preventDefault();
      if (!blocker.trim() || change.isPending) return;
      change.mutate(mode === "block" ? { blocks: blocker.trim() } : { blocker: blocker.trim() }, {
        onSuccess: () => setBlocker(""),
      });
    }}>
      <Field label={t(mode === "block" ? "issueBlockingIdentifier" : "issueDependencyIdentifier")}>
        {props => <Input {...props} value={blocker} disabled={change.isPending} onChange={event => {
          setBlocker(event.target.value);
          if (change.isError) change.reset();
        }} />}
      </Field>
      <Button type="submit" variant="secondary" size="sm" className="justify-self-start"
        disabled={!blocker.trim() || change.isPending}>{t(mode === "block" ? "issueBlockingAdd" : "issueDependencyAdd")}</Button>
    </form>}
    {!!query.data?.blocking.length && <div className="mt-1 grid gap-1.5">
      <h3 id={blockingHeading} className="font-medium">{t("issueBlocking")}</h3>
      <ul aria-labelledby={blockingHeading} className="grid gap-2">
        {query.data.blocking.map(item => <li key={item.id} className="flex min-w-0 items-start justify-between gap-1">
          {related(item)}
          <Button variant="ghost" size="sm" disabled={change.isPending}
            aria-label={t("issueBlockingRemoveNamed", { issue: item.identifier })}
            onClick={() => change.mutate({ unblock: item.id })}>{t("issueDependencyRemove")}</Button>
        </li>)}
      </ul>
    </div>}
    {change.isError && <p role="alert" className="text-caption text-error">{errorMessage(change.error)}</p>}
    <IssueDuplicateRelation issue={issue} editing={mode === "duplicate"}
      onEdit={() => selectMode("duplicate")} onClose={() => selectMode("wait")} />
  </section>;
}
