import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { issueDependenciesQueryOptions, paths, useIssueDependencyMutation, type Issue, type IssueDetail, type IssueDependencies, type Status } from "@baton/core";
import { Badge, Button, Field, PropertyRow } from "@baton/ui";
import { errorMessage } from "../shared/error-message";
import { t } from "../i18n";
import { useIsGuest, useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { IssueHoverCard } from "../shared/issue-hover-card";
import { LoadFeedback } from "../shared/load-feedback";
import { statusLabel } from "../shared/status-label";
import { IssueDuplicateRelation } from "./issue-duplicate-relation";
import { IssueLookupInput } from "./issue-lookup-input";

export function IssueWaitingBadge({ issue }: { issue: Pick<Issue, "waitingCount" | "hasCancelledBlocker"> }) {
  if (!issue.waitingCount) return null;
  return <Badge tone={issue.hasCancelledBlocker ? "danger" : "warning"} className="shrink-0">
    {t("issueWaitingCount", { count: issue.waitingCount })}
  </Badge>;
}

function DependencyEditor({ excludeIssueId, outgoing, change, onClose }: {
  excludeIssueId: string; outgoing: boolean; change: ReturnType<typeof useIssueDependencyMutation>; onClose: () => void;
}) {
  const [draft, setDraft] = useState("");
  const blocker = draft.trim();
  return <form className="grid gap-1.5" onSubmit={event => {
    event.preventDefault();
    if (!blocker || change.isPending) return;
    change.mutate(outgoing ? { blocks: blocker } : { blocker }, { onSuccess: onClose });
  }}>
    <Field label={t(outgoing ? "issueBlockingIdentifier" : "issueDependencyIdentifier")}>
      {props => (
        <IssueLookupInput
          {...props}
          autoFocus
          value={draft}
          excludeIssueId={excludeIssueId}
          disabled={change.isPending}
          onValueChange={next => {
            setDraft(next);
            if (change.isError) change.reset();
          }}
        />
      )}
    </Field>
    <div className="flex flex-wrap gap-1">
      <Button type="submit" variant="secondary" size="sm" disabled={!blocker} loading={change.isPending}>
        {t(outgoing ? "issueBlockingAdd" : "issueDependencyAdd")}
      </Button>
      <Button size="sm" variant="ghost" disabled={change.isPending} onClick={() => {
        change.reset();
        onClose();
      }}>{t("cancel")}</Button>
    </div>
  </form>;
}

export function IssueDependenciesSection({ issue, statuses, editing, onClose }: {
  issue: IssueDetail; statuses: readonly Status[]; editing?: "wait" | "block" | "duplicate"; onClose: () => void;
}) {
  const api = useApi();
  const { id, slug } = useWorkspace();
  const query = useQuery(issueDependenciesQueryOptions(api, id, issue.id));
  const change = useIssueDependencyMutation(api, id, issue.id);
  const guest = useIsGuest();

  function related(item: IssueDependencies["waitingOn"][number]) {
    return <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
      <IssueHoverCard identifier={item.identifier} slug={slug} statuses={statuses}>
        <NavigationLink variant="title" href={paths.issue(slug, item.identifier)} className="min-w-0 text-caption wrap-anywhere">
          <span className="font-mono text-muted">{item.identifier}</span>{" "}{item.title}
        </NavigationLink>
      </IssueHoverCard>
      <Badge tone="neutral">{statusLabel(statuses.find(status => status.key === item.statusKey) ?? item.statusKey)}</Badge>
    </div>;
  }

  return <>
    {query.isError && <LoadFeedback queries={[query]} />}
    {!!query.data?.waitingOn.length && <section aria-label={t("issueDependencies")}>
      <PropertyRow label={t("issueDependencies")}>
        {issue.waitingCount > 0 && <div className="py-1.5"><IssueWaitingBadge issue={issue} /></div>}
        <ul className="grid gap-2">
          {query.data.waitingOn.map(item => <li key={item.id} className="grid min-w-0 gap-1">
            <div className="flex min-w-0 items-start justify-between gap-1">
              {related(item)}
              {!guest && <Button variant="ghost" size="sm" disabled={change.isPending}
                aria-label={t("issueDependencyRemoveNamed", { issue: item.identifier })}
                onClick={() => change.mutate({ removeId: item.id })}>{t("issueDependencyRemove")}</Button>}
            </div>
            {item.state === "cancelled" && <div className="text-caption text-muted">
              <Badge tone="danger">{t("issueDependencyCancelled")}</Badge>
              <p className="mt-1">{t("issueDependencyCancelledHelp")}</p>
            </div>}
          </li>)}
        </ul>
      </PropertyRow>
    </section>}
    {!!query.data?.blocking.length && <section aria-label={t("issueBlocking")}>
      <PropertyRow label={t("issueBlocking")}>
        <ul className="grid gap-2 py-1.5">
          {query.data.blocking.map(item => <li key={item.id} className="flex min-w-0 items-start justify-between gap-1">
            {related(item)}
            {!guest && <Button variant="ghost" size="sm" disabled={change.isPending}
              aria-label={t("issueBlockingRemoveNamed", { issue: item.identifier })}
              onClick={() => change.mutate({ unblock: item.id })}>{t("issueDependencyRemove")}</Button>}
          </li>)}
        </ul>
      </PropertyRow>
    </section>}
    {(editing === "wait" || editing === "block") &&
      <DependencyEditor key={editing} excludeIssueId={issue.id} outgoing={editing === "block"} change={change} onClose={onClose} />}
    {change.isError && <p role="alert" className="text-caption text-error">{errorMessage(change.error)}</p>}
    {(editing === "duplicate" || issue.duplicateOfId || (issue.duplicates?.length ?? 0) > 0) &&
      <IssueDuplicateRelation issue={issue} statuses={statuses} editing={editing === "duplicate"} onClose={onClose} />}
  </>;
}
