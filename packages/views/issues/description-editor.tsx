import type { IssueDetail, Member } from "@baton/core";
import { Button } from "@baton/ui";
import { useId, useState } from "react";
import { t } from "../i18n";
import { useWorkspace } from "../platform/workspace-guard";
import { CommentEditor } from "./comment-editor";
import { useRevisionSave } from "./conflict-dialog";
import { Markdown } from "../shared/markdown";

export function DescriptionEditor({ issue, members, membersReady, membersTruncated, apiBase, save, refetch }: {
  issue: IssueDetail;
  members: readonly Member[];
  membersReady: boolean;
  membersTruncated?: boolean;
  apiBase: string;
  save: (edit: { description: string; revision: number; removed: readonly string[]; uploaded: readonly string[]; overwrite: boolean }) => Promise<unknown>;
  refetch: () => Promise<IssueDetail>;
}) {
  const { slug } = useWorkspace();
  const heading = useId();
  const [editing, setEditing] = useState<IssueDetail>();
  const [removed, setRemoved] = useState<string[]>([]);
  const revisionSave = useRevisionSave("description", async () => {
    await refetch();
    setEditing(undefined);
  });

  return <section aria-labelledby={heading} className="grid gap-3 border-t border-divider pt-5">
    <div className="flex flex-wrap items-center justify-between gap-2">
      <h2 id={heading} className="text-heading font-semibold tracking-tight">{t("issueDescription")}</h2>
      {!editing && <Button variant="ghost" size="sm" onClick={() => {
        revisionSave.clearError();
        setRemoved([]);
        setEditing(issue);
      }}>{t("issueEditDescription")}</Button>}
    </div>
    {editing ? <>
      <CommentEditor initial={editing.description} attachments={editing.attachments} issueId={issue.id} members={members} membersReady={membersReady} membersTruncated={membersTruncated}
        autoFocus label={t("issueDescription")} submitLabel={t("save")} previewBase={apiBase} required={false}
        error={revisionSave.error} pending={revisionSave.pending} onCancel={() => setEditing(undefined)}
        onRemoveStoredAttachment={id => setRemoved(previous => [...previous, id])}
        onSubmit={(description, uploaded) => revisionSave.submit(description, editing.revision, async (revision, overwrite) => {
          await save({ description, revision, removed, uploaded, overwrite });
          setEditing(undefined);
        })} />
      {revisionSave.dialog}
    </> : issue.description ? <Markdown source={issue.description} slug={slug} members={members} membersReady={membersReady} membersTruncated={membersTruncated} apiBase={apiBase} /> :
      <p className="text-muted">{t("issueDescriptionEmpty")}</p>}
  </section>;
}
