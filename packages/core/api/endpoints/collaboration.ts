import { z } from "zod";
import { ActivityListSchema } from "../../activities/schema";
import { AttachmentPreviewSchema, IssueAttachmentListSchema } from "../../attachments/schema";
import { upload } from "../../attachments/upload";
import { CommentSchema, CommentListSchema, CommentRoutingPreviewSchema, CommentReactionsResponseSchema, CreateCommentResponseSchema } from "../../comments/schema";
import { createChatWakeupBody, parseWakeupResponse, WakeupListSchema } from "../../issues/wakeups-schema";
import { SquadEnvelopeSchema, SquadListSchema, SquadArchiveResultSchema, SquadBriefPreviewListSchema, squadBody } from "../../squads/schema";
import {
  ChatEnvelopeSchema, ChatDetailSchema, ChatListPageSchema, ChatPinnedAgentListSchema, ChatPinnedAgentSchema, ChatSuggestionListSchema, ChatSummarySchema, SendChatMessageResponseSchema, StopChatRunResponseSchema,
  PublishedIssueBundleSchema, parseSynthesizedChatDraftResponse, publishChatIssueBundleBody, synthesizeChatDraftBody,
} from "../../chats/schema";
import { RunEventPageSchema } from "../../runs/schema";
import { SquadActiveGraphSchema } from "../../issues/dag-schema";
import { IssueDetailSchema, issueBody } from "../../issues/schema";
import type { ApiClient } from "../client-contract";
import { type RequestContext, responseError, truncated, withQuery } from "../request";
import {
  issuePath, commentPath, attachmentsPath, squadsPath, chatsPath, chatPinnedAgentsPath, chatPinnedAgentPath, chatPinnedAgentsOrderPath, squadPath, chatPath, chatIssuePath, chatSuggestionsPath,
  issueCommentResolvePath, issueCommentPinPath, issueCommentReactionsPath, chatWakeupsPath,
} from "./paths";

/** Squads, chats, issues published from chats, comments, activities, and attachments. */
export function collaborationEndpoints({ request, requestText, baseUrl, options, requestHeaders }: RequestContext) {
  return {
    listSquads({ includeArchived } = {}, scope = {}) {
      return request(() => withQuery(squadsPath, { include_archived: includeArchived }), scope,
        data => SquadListSchema.parse(data));
    },
    getSquad(id, scope = {}) {
      return request(() => squadPath(id), scope, data => SquadEnvelopeSchema.parse(data));
    },
    getSquadBriefPreview(id, scope = {}) {
      return request(() => `${squadPath(id)}/brief-preview`, scope, data => SquadBriefPreviewListSchema.parse(data));
    },
    getSquadActiveGraph(id, scope = {}) {
      return request(() => `${squadPath(id)}/active-graph`, scope, data => SquadActiveGraphSchema.parse(data));
    },
    createSquad(input) {
      return request(squadsPath, { method: "POST", body: squadBody(input) }, data => SquadEnvelopeSchema.parse(data));
    },
    updateSquad(id, input) {
      return request(() => squadPath(id), { method: "PATCH", body: squadBody(input) }, data => SquadEnvelopeSchema.parse(data));
    },
    archiveSquad(id) {
      return request(() => `${squadPath(id)}/archive`, { method: "POST" }, data => SquadArchiveResultSchema.parse(data));
    },
    listChats({ includeArchived, visibility, limit, cursor } = {}, scope = {}) {
      return request(
        () => withQuery(chatsPath, {
          include_archived: includeArchived,
          visibility: visibility && visibility !== "all" ? visibility : undefined,
          limit,
          cursor,
        }),
        scope,
        data => ChatListPageSchema.parse(data),
      );
    },
    getChatSummary(scope = {}) {
      return request(`${chatsPath}/summary`, scope, data => ChatSummarySchema.parse(data));
    },
    listChatPinnedAgents(scope = {}) {
      return request(chatPinnedAgentsPath, scope, data => ChatPinnedAgentListSchema.parse(data));
    },
    pinChatAgent(agentId, scope = {}) {
      return request(
        chatPinnedAgentsPath,
        { ...scope, method: "POST", body: { agent_id: agentId } },
        data => ChatPinnedAgentSchema.parse(data),
      );
    },
    unpinChatAgent(agentId, scope = {}) {
      return request(() => chatPinnedAgentPath(agentId), { ...scope, method: "DELETE" });
    },
    reorderChatPinnedAgents(agentIds, scope = {}) {
      return request(
        chatPinnedAgentsOrderPath,
        { ...scope, method: "PUT", body: { agent_ids: [...agentIds] } },
        data => ChatPinnedAgentListSchema.parse(data),
      );
    },
    markChatRead(chatId, messageId, scope = {}) {
      return request(() => `${chatPath(chatId)}/read`, { ...scope, method: "POST", body: { message_id: messageId } });
    },
    setChatPinned(chatId, pinned, scope = {}) {
      return request(() => `${chatPath(chatId)}/pin`, { ...scope, method: "PUT", body: { pinned } });
    },
    createChat({ agent_id, title, visibility, auto_mode }) {
      return request(
        chatsPath,
        {
          method: "POST",
          body: {
            agent_id,
            title,
            ...(visibility !== undefined ? { visibility } : {}),
            ...(auto_mode !== undefined ? { auto_mode } : {}),
          },
        },
        data => ChatEnvelopeSchema.parse(data),
      );
    },
    getChat(id, { limit, beforeTurnSeq } = {}, scope = {}) {
      return request(() => withQuery(chatPath(id), { limit, before_turn_seq: beforeTurnSeq }), scope,
        data => ChatDetailSchema.parse(data));
    },
    updateChat(id, { title, visibility, auto_mode }) {
      return request(
        () => chatPath(id),
        {
          method: "PATCH",
          body: {
            ...(title !== undefined ? { title } : {}),
            ...(visibility !== undefined ? { visibility } : {}),
            ...(auto_mode !== undefined ? { auto_mode } : {}),
          },
        },
        data => ChatEnvelopeSchema.parse(data),
      );
    },
    sendChatMessage(id, { body, attachment_ids, client_op_id, busy_action, target_run_id, skill_slug, context_project_id }) {
      return request(() => `${chatPath(id)}/messages`, {
        method: "POST",
        body: {
          body,
          attachment_ids,
          client_op_id,
          busy_action,
          target_run_id,
          skill_slug,
          context_project_id,
        },
      }, data => SendChatMessageResponseSchema.parse(data));
    },
    listChatRunEvents(chatId, runId, { afterSeq, limit } = {}, scope = {}) {
      return request(() => withQuery(`${chatPath(chatId)}/runs/${encodeURIComponent(runId)}/events`, {
        after_seq: afterSeq, limit,
      }), scope, data => RunEventPageSchema.parse(data));
    },
    stopChatRun(chatId, runId, queuedAction) {
      return request(() => `${chatPath(chatId)}/runs/${encodeURIComponent(runId)}/stop`, { method: "POST", ...(queuedAction ? { body: { queued_action: queuedAction } } : {}) },
        data => StopChatRunResponseSchema.parse(data));
    },
    ackChatDraftRecovery(chatId, runId) {
      return request(() => `${chatPath(chatId)}/draft-recovery/ack`, { method: "POST", body: { run_id: runId } });
    },
    listChatSuggestions(chatId, scope = {}) {
      return request(
        () => chatSuggestionsPath(chatId),
        scope,
        data => ChatSuggestionListSchema.parse(data),
      );
    },
    refreshChatSuggestions(chatId, messageId, scope = {}) {
      return request(
        () => `${chatSuggestionsPath(chatId)}/refresh`,
        { ...scope, method: "POST", body: { message_id: messageId } },
        data => ChatSuggestionListSchema.parse(data),
      );
    },
    archiveChat(id) {
      return request(() => `${chatPath(id)}/archive`, { method: "POST" }, data => ChatEnvelopeSchema.parse(data));
    },
    restoreChat(id) {
      return request(() => `${chatPath(id)}/restore`, { method: "POST" }, data => ChatEnvelopeSchema.parse(data));
    },
    deleteChat(id) {
      return request(() => chatPath(id), { method: "DELETE" });
    },
    publishChatIssue(chatId, messageId, input, replaceDeletedIssueId) {
      const query = replaceDeletedIssueId ? "?replace_deleted_issue_id=" + encodeURIComponent(replaceDeletedIssueId) : "";
      return request(() => chatIssuePath(chatId, messageId) + query, { method: "POST", body: issueBody(input) }, data => IssueDetailSchema.parse(data));
    },
    getChatIssueReceipt(chatId, messageId, scope = {}) {
      return request(() => chatIssuePath(chatId, messageId), scope, data => {
        const row = z.object({ issue_id: z.string().nullable(), deleted_issue_id: z.string().optional() }).parse(data);
        return { issueId: row.issue_id, deletedIssueId: row.deleted_issue_id };
      });
    },
    synthesizeChatDraft(chatId, input = {}, scope = {}) {
      return request(
        () => `${chatPath(chatId)}/synthesize-draft`,
        { ...scope, method: "POST", body: synthesizeChatDraftBody(input) },
        data => parseSynthesizedChatDraftResponse(data),
      );
    },
    publishChatIssueBundle(chatId, input, scope = {}) {
      return request(
        () => `${chatPath(chatId)}/publish-issue-bundle`,
        { ...scope, method: "POST", body: publishChatIssueBundleBody(input) },
        data => PublishedIssueBundleSchema.parse(data),
      );
    },
    listComments(issueId, scope = {}) {
      return request(() => `${issuePath(issueId)}/comments`, scope, (data, headers) => ({
        ...CommentListSchema.parse(data), truncated: truncated(headers),
      }));
    },
    previewCommentRouting(issueId, { body, replyToId }, scope = {}) {
      return request(() => `${issuePath(issueId)}/comments/preview`, {
        ...scope, method: "POST", body: { body, reply_to_id: replyToId },
      }, data => CommentRoutingPreviewSchema.parse(data));
    },
    createComment(issueId, { body, replyToId, isNote, attachmentIds, client_op_id, busy_actions }) {
      return request(() => `${issuePath(issueId)}/comments`, {
        method: "POST",
        body: {
          body,
          reply_to_id: replyToId,
          is_note: isNote,
          attachment_ids: attachmentIds,
          client_op_id,
          busy_actions,
        },
      }, (data) => CreateCommentResponseSchema.parse(data));
    },
    updateComment(id, { body, revision }) {
      return request(() => commentPath(id), { method: "PATCH", body: { body, revision } }, (data) => CommentSchema.parse(data));
    },
    deleteComment(id) {
      return request(() => commentPath(id), { method: "DELETE" });
    },
    resolveComment(issueId, commentId, resolved, scope = {}) {
      return request(
        () => issueCommentResolvePath(issueId, commentId),
        { ...scope, method: "PATCH", body: { resolved } },
        (data) => CommentSchema.parse(data),
      );
    },
    pinComment(issueId, commentId, pinned, scope = {}) {
      return request(
        () => issueCommentPinPath(issueId, commentId),
        { ...scope, method: "PATCH", body: { pinned } },
        (data) => CommentSchema.parse(data),
      );
    },
    toggleCommentReaction(issueId, commentId, emoji, scope = {}) {
      return request(
        () => issueCommentReactionsPath(issueId, commentId),
        { ...scope, method: "POST", body: { emoji } },
        (data) => CommentReactionsResponseSchema.parse(data),
      );
    },
    listChatWakeups(chatId, scope = {}) {
      return request(
        () => chatWakeupsPath(chatId),
        scope,
        (data) => WakeupListSchema.parse(data),
      );
    },
    createChatWakeup(chatId, input, scope = {}) {
      return request(
        () => chatWakeupsPath(chatId),
        { ...scope, method: "POST", body: createChatWakeupBody(input) },
        (data) => parseWakeupResponse(data),
      );
    },
    listActivities(issueId, scope = {}) {
      return request(() => `${issuePath(issueId)}/activities`, scope, (data, headers) => ({
        ...ActivityListSchema.parse(data), truncated: truncated(headers),
      }));
    },
    uploadAttachment(file, uploadOptions = {}) {
      return upload(baseUrl + attachmentsPath, file, uploadOptions, options.XMLHttpRequestImpl ?? globalThis.XMLHttpRequest,
        () => requestHeaders("POST"), responseError);
    },
    deleteAttachment(id) {
      return request(() => `${attachmentsPath}/${encodeURIComponent(id)}`, { method: "DELETE" });
    },
    previewAttachment(id, scope = {}) {
      return request(() => `${attachmentsPath}/${encodeURIComponent(id)}/preview`, scope, data => AttachmentPreviewSchema.parse(data));
    },
    attachmentText(id, scope = {}) {
      return requestText(() => `${attachmentsPath}/${encodeURIComponent(id)}`, scope);
    },
    listIssueAttachments(issueId, scope = {}) {
      return request(() => `${issuePath(issueId)}/attachments`, scope, (data, headers) => ({ ...IssueAttachmentListSchema.parse(data), truncated: truncated(headers) }));
    },
  } satisfies Partial<ApiClient>;
}
