import { useState } from "react";
import { paths, useMarkIssueDuplicateMutation, type Issue } from "@baton/core";
import { Button, Field, PropertyRow } from "@baton/ui";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";
import { IssueHoverCard } from "../shared/issue-hover-card";
import { IssueLookupInput } from "./issue-lookup-input";

export function IssueDuplicateRelation({ issue, editing, onClose }: {
  issue: Issue;
  editing: boolean;
  onClose: () => void;
}) {
  const api = useApi();
  const { id, slug } = useWorkspace();
  const change = useMarkIssueDuplicateMutation(api, id);
  const [draft, setDraft] = useState("");
  const target = draft.trim().replace(/^#+/u, "").trim();
  const canonical = issue.duplicateOfIdentifier ?? issue.duplicateOfId;

  function close() {
    setDraft("");
    change.reset();
    onClose();
  }

  return <section aria-label={t("issueDuplicateHeading")} className="grid gap-2">
    {canonical && <PropertyRow label={t("issueDuplicateHeading")}>
      <div data-duplicate-banner={canonical} className="flex flex-wrap items-center gap-1 px-1.5 py-1 text-caption">
      <IssueHoverCard identifier={canonical} slug={slug}>
        <NavigationLink variant="title" href={paths.issue(slug, canonical)} className="font-medium text-warning-ink!">
          {t("issueDuplicateBanner", { identifier: canonical })}
        </NavigationLink>
      </IssueHoverCard>
      <Button variant="ghost" size="sm" loading={change.isPending}
        onClick={() => change.mutate({ id: issue.id, duplicateOf: null })}>{t("issueDuplicateClear")}</Button>
      </div>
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
