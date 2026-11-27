import type { ApiClient } from "../api/client";
import type { ListRunEventsInput, RunEventPage } from "../runs/schema";
import type {
  Chat,
  ChatDetail,
  ChatListPage,
  CreateChatInput,
  GetChatInput,
  ListChatsInput,
  SendChatMessageInput,
  SendChatMessageResponse,
  StopChatRunResponse,
  UpdateChatInput,
} from "./schema";

export function listChats(
  client: Pick<ApiClient, "listChats">,
  input?: ListChatsInput,
  scope?: { workspaceId?: string | null; signal?: AbortSignal },
): Promise<ChatListPage> {
  return client.listChats(input, scope);
}

export function createChat(client: Pick<ApiClient, "createChat">, input: CreateChatInput): Promise<Chat> {
  return client.createChat(input);
}

export function getChat(
  client: Pick<ApiClient, "getChat">,
  id: string,
  input?: GetChatInput,
  scope?: { workspaceId?: string | null; signal?: AbortSignal },
): Promise<ChatDetail> {
  return client.getChat(id, input, scope);
}

export function updateChat(client: Pick<ApiClient, "updateChat">, id: string, input: UpdateChatInput): Promise<Chat> {
  return client.updateChat(id, input);
}

export function sendChatMessage(
  client: Pick<ApiClient, "sendChatMessage">,
  id: string,
  input: SendChatMessageInput,
): Promise<SendChatMessageResponse> {
  return client.sendChatMessage(id, input);
}

export function listChatRunEvents(
  client: Pick<ApiClient, "listChatRunEvents">,
  chatId: string,
  runId: string,
  input?: ListRunEventsInput,
  scope?: { workspaceId?: string | null; signal?: AbortSignal },
): Promise<RunEventPage> {
  return client.listChatRunEvents(chatId, runId, input, scope);
}

export function stopChatRun(
  client: Pick<ApiClient, "stopChatRun">,
  chatId: string,
  runId: string,
): Promise<StopChatRunResponse> {
  return client.stopChatRun(chatId, runId);
}

export function ackChatDraftRecovery(
  client: Pick<ApiClient, "ackChatDraftRecovery">,
  chatId: string,
  runId: string,
): Promise<void> {
  return client.ackChatDraftRecovery(chatId, runId);
}

export function archiveChat(client: Pick<ApiClient, "archiveChat">, id: string): Promise<Chat> {
  return client.archiveChat(id);
}

export function restoreChat(client: Pick<ApiClient, "restoreChat">, id: string): Promise<Chat> {
  return client.restoreChat(id);
}

export function deleteChat(client: Pick<ApiClient, "deleteChat">, id: string): Promise<void> {
  return client.deleteChat(id);
}
