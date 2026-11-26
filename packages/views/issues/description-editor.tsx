import type { IssueDetail, Member, UpdateIssueInput } from "@baton/core";
import { Button } from "@baton/ui";
import { useId, useState } from "react";
import { t } from "../i18n";
import { useWorkspace } from "../layout/workspace-guard";
import { CommentEditor } from "./comment-editor";
import { useRevisionSave } from "./conflict-dialog";
import { Markdown } from "./markdown";

export function DescriptionEditor({ issue, members, apiBase, save, discard }: {
  issue: IssueDetail;
  members: readonly Member[];
  apiBase: string;
  save: (input: UpdateIssueInput) => Promise<unknown>;
  discard: (current: { title: string; description: string; revision: number }) => void;
}) {
  const { slug } = useWorkspace();
  const heading = useId();
  const [editing, setEditing] = useState<IssueDetail>();
  const revisionSave = useRevisionSave("description", current => {
    if ("description" in current) discard(current);
    setEditing(undefined);
  });

  return <section aria-labelledby={heading} className="grid gap-3 border-t border-divider pt-5">
    <div className="flex flex-wrap items-center justify-between gap-2">
      <h2 id={heading} className="text-heading font-semibold">{t("issueDescription")}</h2>
      {!editing && <Button variant="ghost" onClick={() => {
        revisionSave.clearError();
        setEditing(issue);
      }}>{t("issueEditDescription")}</Button>}
    </div>
    {editing ? <>
      <CommentEditor initial={editing.description} attachments={editing.attachments} issueId={issue.id} members={members}
        autoFocus label={t("issueDescription")} submitLabel={t("save")} previewBase={apiBase} required={false}
        error={revisionSave.error} pending={revisionSave.pending} onCancel={() => setEditing(undefined)}
        onSubmit={(description, descriptionAttachmentIds) => revisionSave.submit(description, editing.revision, async revision => {
          await save({ description, descriptionAttachmentIds, revision });
          setEditing(undefined);
        })} />
      {revisionSave.dialog}
    </> : issue.description ? <Markdown source={issue.description} slug={slug} members={members} apiBase={apiBase} /> :
      <p className="text-muted">{t("issueDescriptionEmpty")}</p>}
  </section>;
}
