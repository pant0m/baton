import { computeSelectionAnchorContext, useCreateDocCommentMutation, type DocDetail, type Member } from "@baton/core";
import { Button, Callout, Field, Input } from "@baton/ui";
import { useState } from "react";
import { t } from "../i18n";
import { CommentEditor } from "../issues/comment-editor";
import { useApi } from "../platform/api-context";
import { useWorkspace } from "../platform/workspace-guard";
import { errorMessage } from "../shared/error-message";

import type { SelectionAnchor } from "./body-decorations";

export function DocCommentComposer({ doc, members, parentId, initialAnchor, onSubmitted, onClose }: {
  doc: DocDetail; members: readonly Member[]; parentId?: string; initialAnchor?: SelectionAnchor;
  onSubmitted: () => void; onClose: () => void;
}) {
  const create = useCreateDocCommentMutation(useApi(), useWorkspace().id);
  const [quote, setQuote] = useState(initialAnchor?.anchorQuote ?? "");
  const [unavailable, setUnavailable] = useState(false);
  return <section role="dialog" aria-label={t("docCommentPopoverTitle")} className="grid gap-3 rounded-panel border border-divider p-3">
    {!parentId && <Field label={t("docCommentQuoteLabel")}>{control => <Input {...control}
      placeholder={t("docCommentQuotePlaceholder")} value={quote} onChange={event => setQuote(event.currentTarget.value)} />}</Field>}
    {unavailable ? <><Callout tone="warning">{t("docCommentAgentUnavailable")}</Callout>
      <Button onClick={onSubmitted}>{t("docTabComments")}</Button></> :
      <CommentEditor issueId={doc.id} members={members} comment="discussion" allowUploads={false}
        label={t("docCommentBodyLabel")} submitLabel={t("docCommentSubmit")} pending={create.isPending}
        onCancel={onClose} autoFocus error={create.isError ? errorMessage(create.error) : undefined}
        onSubmit={async body => {
          try {
            const saved = await create.mutateAsync({ docId: doc.id, input: {
              body: body.trim(), parentId, ...(initialAnchor && initialAnchor.anchorQuote === quote ? initialAnchor : computeSelectionAnchorContext(doc.content, quote)),
            } });
            if (saved.unavailable_agents?.length) setUnavailable(true);
            else onSubmitted();
          } catch {
            // The mutation error is rendered alongside the retained draft.
          }
        }} />}
  </section>;
}
