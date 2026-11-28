import { ApiError, issueQueryOptions, paths, type ChatDraftScope, type ChatMessage } from "@baton/core";
import { Button } from "@baton/ui";
import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { tChats } from "../i18n/zh-chats";
import { GlobalCreateIssue } from "../layout/global-create-issue";
import { useAuth } from "../layout/auth-guard";
import { useWorkspace } from "../layout/workspace-guard";
import { useApi } from "../platform/api-context";
import { NavigationLink, useNavigation } from "../platform/navigation";
import { useChatDraftStore, useChatDraftScopeStore } from "./chat-draft-store";

const createRequest =
  /^(?:请(?:你)?|麻烦(?:你)?|帮我|请帮我)?\s*(?:(?:把|将|用)[^\n]{1,240}?(?:(?:建(?:立)?|创(?:建|立)|转)(?:成|为)?)|(?:新建|创建|建立|建个|建一条|建一个))\s*(?:一[条个项份]|个)?(?:Baton\s*)?(?:本地|工作区)?(?:的)?(?:任务|待办|工单)/iu;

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
    queryKey: ["chatIssueReceipt", me.user.id, workspace.id, message.chatId, message.id, id],
    queryFn: async () => {
      const status = await api.getChatIssueReceipt(message.chatId, message.id);
      const liveIssue = status.issueId && status.issueId !== id ? await api.getIssue(status.issueId) : null;
      return { ...status, liveIssue };
    },
    enabled: !!id && missing,
  });
  const deleted = missing && receipt.data?.deletedIssueId === id;
  const requested = message.role === "user" && createRequest.test(message.body.trim());
  const content =
    requested && previous && /(?:上(?:一条|面|述)|刚才)/u.test(message.body) ? previous.body : message.body;
  const quotedTitle = requested ? /[「『“"]([^」』”"\n]+)[」』”"]/u.exec(message.body)?.[1] : undefined;
  const title = (quotedTitle ?? content.trim().split(/\r?\n/u)[0] ?? "").slice(0, 160);
  if (id && !deleted) {
    const live = missing ? receipt.data?.liveIssue : issue.data;
    if (live)
      return (
        <p className="text-caption" role="status">
          {tChats("chatIssuePublished")}{" "}
          <NavigationLink href={paths.issue(workspace.slug, live.identifier)}>
            {live.identifier} · {live.title}
          </NavigationLink>
        </p>
      );
    return (
      <p className="text-caption text-muted" role="status">
        {issue.isError ? tChats("chatIssueLinkUnavailable") : tChats("chatIssueChecking")}
      </p>
    );
  }
  return (
    <div>
      {deleted && <p className="text-caption text-muted" role="status">{tChats("chatIssueDeleted")}</p>}
      <Button
        variant={requested ? "secondary" : "ghost"}
        className="min-h-7 px-2 py-0.5 text-caption"
        onClick={() => setOpen(true)}
      >
        {tChats(deleted ? "chatIssueRecreate" : requested ? "chatIssueSuggested" : "chatIssueCreate")}
      </Button>
      {open && (
        <GlobalCreateIssue
          onClose={() => setOpen(false)}
          chatDraft={{
            chatId: message.chatId,
            messageId: message.id,
            replaceDeletedIssueId: deleted ? id ?? undefined : undefined,
            title,
            description: content,
            fields: store.getState().getIssueDraft(message.id),
            onEdit: (patch) => store.getState().setIssueDraft(message.id, patch),
            onDeleted: (id) => setUpdatedReceipt({ id, previous: published ?? undefined }),
            onReceipt: (id) => {
              store.getState().setIssueDraft(message.id, null);
              setUpdatedReceipt({ id, previous: published ?? undefined });
            },
          }}
        />
      )}
    </div>
  );
}

export function ChatIssueAttachment({ scope }: { scope: ChatDraftScope }) {
  const workspace = useWorkspace();
  const api = useApi();
  const { pathname } = useNavigation();
  const prefix = `/${workspace.slug}/issues/`;
  const ref = pathname.startsWith(prefix) ? pathname.slice(prefix.length) : "";
  const issue = useQuery({ ...issueQueryOptions(api, workspace.id, ref), enabled: !!ref && !ref.includes("/") });
  const draft = useChatDraftStore(scope, (state) => state.draft);
  const setDraft = useChatDraftStore(scope, (state) => state.setDraft);
  const label = tChats("chatAttachedIssue") + " · ";
  // The reference is part of the editable, owner-scoped draft, including during surface changes and retries.
  if (draft.startsWith(label)) {
    const separator = draft.indexOf("\n\n");
    return (
      <Button
        variant="ghost"
        className="justify-self-start text-caption"
        onClick={() => setDraft(separator < 0 ? "" : draft.slice(separator + 2))}
      >
        {tChats("chatRemoveIssue")}
      </Button>
    );
  }
  if (!issue.data) return null;
  const reference = `${label}${issue.data.identifier} · ${issue.data.title.replace(/[\r\n]+/gu, " ")}`;
  return (
    <Button
      variant="ghost"
      className="justify-self-start text-caption"
      onClick={() => setDraft(`${reference}\n\n${draft}`)}
    >
      {tChats("chatAttachIssue")} · {issue.data.identifier}
    </Button>
  );
}
