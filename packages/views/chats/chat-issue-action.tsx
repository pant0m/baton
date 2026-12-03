import {
  ApiError, chatIssueIntent, chatIssueReceiptQueryOptions, issueQueryOptions, paths, type ChatMessage,
} from "@baton/core";
import { Button } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { lazy, Suspense, useState } from "react";
import { t } from "../i18n";
import { useAuth } from "../platform/auth-context";
import { useWorkspace } from "../platform/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink } from "../platform/navigation";
import { OverlayLoading } from "../shared/load-feedback";
import { useChatDraftScopeStore } from "./chat-draft-store";

const GlobalCreateIssue = lazy(() =>
  import("../issues/global-create-issue").then(({ GlobalCreateIssue }) => ({ default: GlobalCreateIssue })),
);

export function ChatIssueAction({ message, previous }: { message: ChatMessage; previous?: ChatMessage }) {
  const workspace = useWorkspace();
  const api = useApi();
  const { me } = useAuth();
  const store = useChatDraftScopeStore({ userId: me.user.id, workspaceId: workspace.id, chatId: message.chatId });
  const [open, setOpen] = useState(false);
  const [updatedReceipt, setUpdatedReceipt] = useState<{ id: string; previous?: string }>();
  const published = message.publishedIssueId;
  const id = updatedReceipt && (!published || published === updatedReceipt.previous) ? updatedReceipt.id : published;
  const issue = useQuery({ ...issueQueryOptions(api, workspace.id, id ?? ""), enabled: !!id });
  const missing = issue.error instanceof ApiError && issue.error.status === 404 && issue.error.code === "not_found";
  const receipt = useQuery({
    ...chatIssueReceiptQueryOptions(api, workspace.id, {
      userId: me.user.id, chatId: message.chatId, messageId: message.id, issueId: id ?? null,
    }),
    enabled: !!id && missing,
  });
  const deleted = missing && receipt.data?.deletedIssueId === id;
  const { requested, title, description: content } = chatIssueIntent(message, previous);
  if (id && !deleted) {
    const live = missing ? receipt.data?.liveIssue : issue.data;
    if (live)
      return (
        <p className="text-caption" role="status">
          {t("chatIssuePublished")}{" "}
          <NavigationLink href={paths.issue(workspace.slug, live.identifier)}>
            {live.identifier} · {live.title}
          </NavigationLink>
        </p>
      );
    return (
      <p className="text-caption text-muted" role="status">
        {issue.isError ? t("chatIssueLinkUnavailable") : t("chatIssueChecking")}
      </p>
    );
  }
  return (
    <div>
      {deleted && <p className="text-caption text-muted" role="status">{t("chatIssueDeleted")}</p>}
      <Button
        variant={requested ? "secondary" : "ghost"}
        className="min-h-7 px-2 py-0.5 text-caption"
        onClick={() => setOpen(true)}
      >
        {t(deleted ? "chatIssueRecreate" : requested ? "chatIssueSuggested" : "chatIssueCreate")}
      </Button>
      {open && (
        <Suspense fallback={<OverlayLoading />}>
          <GlobalCreateIssue
            onClose={() => setOpen(false)}
            chatDraft={{
              chatId: message.chatId,
              messageId: message.id,
              replaceDeletedIssueId: deleted ? id ?? undefined : undefined,
              title,
              description: content,
              attachmentNames: message.attachments.map(file => file.filename),
              fields: store.getState().getIssueDraft(message.id),
              onEdit: (patch) => store.getState().setIssueDraft(message.id, patch),
              onDeleted: (id) => setUpdatedReceipt({ id, previous: published ?? undefined }),
              onReceipt: (id) => {
                store.getState().setIssueDraft(message.id, null);
                setUpdatedReceipt({ id, previous: published ?? undefined });
              },
            }}
          />
        </Suspense>
      )}
    </div>
  );
}
