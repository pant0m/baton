import { useCreateDocCommentMutation, type DocComment, type Member } from "@baton/core";
import { t } from "../i18n";
import { CommentEditor } from "../issues/comment-editor";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";

import type { SelectionAnchor } from "./body-decorations";

export function DocCommentComposer({ docId, members, parentId, anchor, onSubmitted, onClose }: {
  docId: string; members: readonly Member[]; parentId?: string; anchor?: SelectionAnchor;
  onSubmitted: (comment: DocComment) => void; onClose: () => void;
}) {
  const create = useCreateDocCommentMutation(useApi(), useWorkspace().id);
  return <CommentEditor issueId={docId} members={members} comment="discussion" compact allowUploads={false}
    label={t("docCommentBodyLabel")} submitLabel={t("docCommentSubmit")} pending={create.isPending}
    onCancel={onClose} autoFocus error={create.isError ? errorMessage(create.error) : undefined}
    onSubmit={body => create.mutateAsync(
      { docId, input: { body: body.trim(), parentId, ...(anchor?.anchorQuote ? anchor : {}) } },
      { onSuccess: onSubmitted },
    ).catch(() => undefined)} />;
}
