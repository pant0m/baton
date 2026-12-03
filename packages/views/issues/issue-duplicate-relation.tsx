import { useId, useState } from "react";
import { paths, useMarkIssueDuplicateMutation, type Issue } from "@baton/core";
import { Button, Field, Input } from "@baton/ui";
import { t } from "../i18n";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";
import { IssueHoverCard } from "../shared/issue-hover-card";

export function IssueDuplicateRelation({ issue, editing, onEdit, onClose }: {
  issue: Issue;
  editing: boolean;
  onEdit: () => void;
  onClose: () => void;
}) {
  const api = useApi();
  const { id, slug } = useWorkspace();
  const heading = useId();
  const change = useMarkIssueDuplicateMutation(api, id);
  const [draft, setDraft] = useState("");
  const target = draft.trim().replace(/^#+/u, "").trim();
  const canonical = issue.duplicateOfIdentifier ?? issue.duplicateOfId;

  function close() {
    setDraft("");
    change.reset();
    onClose();
  }

  return <section aria-labelledby={heading} className="grid gap-2 border-t border-divider pt-2">
    <div className="flex flex-wrap items-center justify-between gap-1">
      <h4 id={heading} className="font-medium">{t("issueDuplicateHeading")}</h4>
      {!canonical && !editing && <Button variant="ghost" size="sm" onClick={onEdit}>{t("issueMarkDuplicateButton")}</Button>}
    </div>
    {canonical && <div data-duplicate-banner={canonical} className="flex flex-wrap items-center justify-between gap-2 rounded-control bg-warning-surface p-2 text-caption">
      <IssueHoverCard identifier={canonical} slug={slug}>
        <NavigationLink variant="title" href={paths.issue(slug, canonical)} className="font-medium text-warning-ink!">
          {t("issueDuplicateBanner", { identifier: canonical })}
        </NavigationLink>
      </IssueHoverCard>
      <Button variant="ghost" size="sm" loading={change.isPending}
        onClick={() => change.mutate({ id: issue.id, duplicateOf: null })}>{t("issueDuplicateClear")}</Button>
    </div>}
    {editing && !canonical && <form className="grid gap-2" onSubmit={event => {
      event.preventDefault();
      if (!target || change.isPending) return;
      change.mutate({ id: issue.id, duplicateOf: target }, { onSuccess: close });
    }}>
      <Field label={t("issueDuplicateInputLabel")}>
        {props => <Input {...props} autoFocus placeholder={t("issueDuplicateInputPlaceholder")} value={draft}
          disabled={change.isPending} onChange={event => {
            setDraft(event.target.value);
            if (change.isError) change.reset();
          }} />}
      </Field>
      <div className="flex flex-wrap gap-1.5">
        <Button size="sm" type="submit" disabled={!target} loading={change.isPending}>{t("issueDuplicateConfirm")}</Button>
        <Button size="sm" variant="ghost" disabled={change.isPending} onClick={close}>{t("cancel")}</Button>
      </div>
    </form>}
    {change.isError && <p role="alert" className="text-caption text-error">{errorMessage(change.error)}</p>}
  </section>;
}
