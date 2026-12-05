import { useState } from "react";
import { paths, useMarkIssueDuplicateMutation, type IssueDetail, type Status } from "@baton/core";
import { Badge, Button, Field, PropertyRow } from "@baton/ui";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useIsGuest, useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";
import { IssueHoverCard } from "../shared/issue-hover-card";
import { statusLabel } from "../shared/status-label";
import { IssueLookupInput } from "./issue-lookup-input";

export function IssueDuplicateRelation({ issue, statuses, editing, onClose }: {
  issue: IssueDetail;
  statuses?: readonly Status[];
  editing: boolean;
  onClose: () => void;
}) {
  const api = useApi();
  const { id, slug } = useWorkspace();
  const change = useMarkIssueDuplicateMutation(api, id);
  const guest = useIsGuest();
  const [draft, setDraft] = useState("");
  const target = draft.trim().replace(/^#+/u, "").trim();
  const canonical = issue.duplicateOfIdentifier ?? issue.duplicateOfId;
  const reverseDuplicates = issue.duplicates ?? [];

  function close() {
    setDraft("");
    change.reset();
    onClose();
  }

  return <section aria-label={t("issueDuplicateHeading")} className="grid gap-2">
    {canonical && <PropertyRow label={t("issueDuplicateHeading")}>
      <div data-duplicate-banner={canonical} className="flex flex-wrap items-center gap-1 px-1.5 py-1 text-caption">
      <IssueHoverCard identifier={canonical} slug={slug} statuses={statuses}>
        <NavigationLink variant="title" href={paths.issue(slug, canonical)} className="font-medium text-warning-ink!">
          {t("issueDuplicateBanner", { identifier: canonical })}
        </NavigationLink>
      </IssueHoverCard>
      {!guest && <Button variant="ghost" size="sm" loading={change.isPending}
        onClick={() => { void change.mutateAsync({ id: issue.id, duplicateOf: null }).catch(() => undefined); }}>{t("issueDuplicateClear")}</Button>}
      </div>
    </PropertyRow>}
    {reverseDuplicates.length > 0 && <PropertyRow label={t("issueReverseDuplicatesLabel")}>
      <ul className="grid gap-1.5 py-1">
        {reverseDuplicates.map(dup => {
          const dupStatus = statuses?.find(item => item.key === dup.statusKey) ?? dup.statusKey;
          return (
            <li key={dup.id} className="flex min-w-0 flex-wrap items-center gap-1.5 text-caption">
              <Badge tone="neutral">{statusLabel(dupStatus)}</Badge>
              <IssueHoverCard identifier={dup.identifier} slug={slug} statuses={statuses}>
                <NavigationLink
                  variant="title"
                  href={paths.issue(slug, dup.identifier)}
                  className="inline-flex min-w-0 items-baseline gap-1.5"
                >
                  <span className="shrink-0 font-mono tabular-nums text-muted">{dup.identifier}</span>
                  <span className="truncate text-ink">{dup.title}</span>
                </NavigationLink>
              </IssueHoverCard>
            </li>
          );
        })}
      </ul>
    </PropertyRow>}
    {editing && !canonical && <form className="grid gap-2" onSubmit={event => {
      event.preventDefault();
      if (!target || change.isPending) return;
      void change.mutateAsync({ id: issue.id, duplicateOf: target }).then(close).catch(() => undefined);
    }}>
      <Field label={t("issueDuplicateInputLabel")}>
        {props => (
          <IssueLookupInput
            {...props}
            autoFocus
            placeholder={t("issueDuplicateInputPlaceholder")}
            value={draft}
            excludeIssueId={issue.id}
            disabled={change.isPending}
            onValueChange={next => {
              setDraft(next);
              if (change.isError) change.reset();
            }}
          />
        )}
      </Field>
      <div className="flex flex-wrap gap-1.5">
        <Button size="sm" type="submit" disabled={!target} loading={change.isPending}>{t("issueDuplicateConfirm")}</Button>
        <Button size="sm" variant="ghost" disabled={change.isPending} onClick={close}>{t("cancel")}</Button>
      </div>
    </form>}
    {change.isError && <p role="alert" className="text-caption text-error">{errorMessage(change.error)}</p>}
  </section>;
}
