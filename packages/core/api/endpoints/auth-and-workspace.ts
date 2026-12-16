import { z } from "zod";
import {
  parseWorkspaceCodeSettingsResponse, updateWorkspaceCodeSettingsBody, WorkspaceRepositoryListSchema,
} from "../../code-settings/schema";
import {
  AcceptInviteResponseSchema, CreateWorkspaceInviteResponseSchema, DepartureImpactSchema, GuestProjectsSchema, MemberEnvelopeSchema,
  MemberListSchema, MemberOverviewSchema, PersonalInviteListSchema, PublicInviteEnvelopeSchema, WorkspaceInviteListSchema,
} from "../../members/schema";
import {
  MessagingChannelListSchema, parseMessagingChannelResponse, parseWeixinQRSessionResponse,
  upsertMessagingChannelBody, WeixinQRPollSchema,
} from "../../messaging-channels/schema";
import { SearchWorkspaceResponseSchema } from "../../search/schema";
import { parseEncryptionStatusResponse } from "../../security/schema";
import {
  parseNotificationPreferencesResponse, updateNotificationPreferencesBody,
} from "../../notifications/schema";
import {
  CreatedWebhookSchema, createWebhookBody, updateWebhookBody, WebhookListSchema, WebhookSchema,
} from "../../webhooks/schema";
import {
  AccessTokenListSchema, AccountDeletionPreflightSchema, AuthProvidersSchema, AuthSessionListSchema, CliRemoteLoginSchema, CreatedAccessTokenSchema,
  DeleteAccountResponseSchema, LogoutSchema, MeSchema, RevokeOtherSessionsSchema, SendCodeSchema, VerifyCodeSchema, WorkspaceSchema,
} from "../schema";
import type { ApiClient } from "../client-contract";
import { type RequestContext, truncated, withQuery } from "../request";
import {
  agentMessagingChannelPath, agentWeixinQRPath, agentWeixinQRSessionPath, cliRemoteLoginPath, messagingChannelPath, messagingChannelsPath,
  notificationPreferencesPath, searchPath, securityEncryption, securityRotateDek, webhookPath, webhooksPath,
  workspaceCodeSettingsPath, workspaceRepositoriesPath,
} from "./paths";

const deleteWorkspaceResponseSchema = z.object({ deleted: z.literal(true) });
const updateNameResponseSchema = MeSchema.pick({ user: true });

/** Sign-in, the signed-in account, workspaces, access tokens, and workspace members. */
export function authAndWorkspaceEndpoints({ request }: RequestContext) {
  return {
    getAuthProviders(scope = {}) {
      return request(
        "/api/auth/providers",
        { workspaceId: null, ...scope },
        (data) => AuthProvidersSchema.parse(data),
      );
    },
    sendCode(email) {
      return request(
        "/api/auth/send-code",
        { method: "POST", body: { email } },
        (data) => SendCodeSchema.parse(data),
      );
    },
    verifyCode(email, code) {
      return request(
        "/api/auth/verify-code",
        { method: "POST", body: { email, code } },
        (data) => VerifyCodeSchema.parse(data),
      );
    },
    logout() {
      return request("/api/auth/logout", { method: "POST" }, (data) => LogoutSchema.parse(data));
    },
    getCliRemoteLogin(code, scope = {}) {
      return request(
        () => cliRemoteLoginPath(code),
        { workspaceId: null, ...scope },
        (data) => CliRemoteLoginSchema.parse(data),
      );
    },
    approveCliRemoteLogin(code, scope = {}) {
      return request(
        () => `${cliRemoteLoginPath(code)}/approve`,
        { workspaceId: null, ...scope, method: "POST", body: {} },
        (data) => CliRemoteLoginSchema.parse(data),
      );
    },
    cancelCliRemoteLogin(code, scope = {}) {
      return request(
        () => `${cliRemoteLoginPath(code)}/cancel`,
        { workspaceId: null, ...scope, method: "POST", body: {} },
        (data) => CliRemoteLoginSchema.parse(data),
      );
    },
    getMe(scope = {}) {
      return request("/api/me", scope, (data) => MeSchema.parse(data));
    },
    updateName(name) {
      return request(
        "/api/me",
        { method: "PATCH", body: { name } },
        (data) => updateNameResponseSchema.parse(data),
      );
    },
    updateMe(input) {
      const body: Record<string, string | boolean | null> = {};
      if (input.name !== undefined) body.name = input.name;
      if (input.aboutMe !== undefined) body.about_me = input.aboutMe;
      if (input.avatar !== undefined) body.avatar = input.avatar;
      if (input.interfaceLanguage !== undefined) body.interface_language = input.interfaceLanguage;
      if (input.interfaceLanguageIfUnset !== undefined) body.interface_language_if_unset = input.interfaceLanguageIfUnset;
      if (input.timezone !== undefined) body.timezone = input.timezone;
      return request(
        "/api/me",
        { method: "PATCH", body },
        (data) => updateNameResponseSchema.parse(data),
      );
    },
    getNotificationPreferences(scope = {}) {
      return request(
        notificationPreferencesPath,
        scope,
        (data) => parseNotificationPreferencesResponse(data),
      );
    },
    updateNotificationPreferences(input) {
      return request(
        notificationPreferencesPath,
        { method: "PATCH", body: updateNotificationPreferencesBody(input) },
        (data) => parseNotificationPreferencesResponse(data),
      );
    },
    listSessions(scope = {}) {
      return request(
        "/api/sessions",
        scope,
        (data) => AuthSessionListSchema.parse(data),
      );
    },
    revokeSession(id) {
      return request(() => `/api/sessions/${encodeURIComponent(id)}`, { method: "DELETE" });
    },
    revokeOtherSessions() {
      return request(
        "/api/sessions/revoke-others",
        { method: "POST" },
        (data) => RevokeOtherSessionsSchema.parse(data),
      );
    },
    getAccountDeletionPreflight(scope = {}) {
      return request(
        "/api/me/deletion/preflight",
        { workspaceId: null, ...scope },
        (data) => AccountDeletionPreflightSchema.parse(data),
      );
    },
    sendAccountDeletionCode(email) {
      return request(
        "/api/me/deletion/code",
        { method: "POST", workspaceId: null, body: { email } },
        (data) => SendCodeSchema.parse(data),
      );
    },
    deleteAccount({ email, code, workspaceIdsToDelete }) {
      return request(
        "/api/me/deletion",
        { method: "POST", workspaceId: null, body: { email, code, workspace_ids_to_delete: workspaceIdsToDelete } },
        (data) => DeleteAccountResponseSchema.parse(data),
      );
    },
    createWorkspace(input) {
      return request(
        "/api/workspaces",
        {
          method: "POST",
          body: {
            name: input.name,
            slug: input.slug,
            issue_prefix: input.issuePrefix || undefined,
          },
        },
        (data) => WorkspaceSchema.parse(data),
      );
    },
    updateWorkspace(input) {
      const body: Record<string, string> = {};
      if (input.name !== undefined) body.name = input.name;
      if (input.agentIssueCompletion !== undefined) body.agent_issue_completion = input.agentIssueCompletion;
      return request("/api/workspace", { method: "PATCH", body }, (data) => WorkspaceSchema.parse(data));
    },
    deleteWorkspace(confirmSlug, scope = {}) {
      return request(
        "/api/workspace",
        { ...scope, method: "DELETE", body: { confirm_slug: confirmSlug } },
        (data) => deleteWorkspaceResponseSchema.parse(data),
      );
    },
    getWorkspaceCodeSettings(scope = {}) {
      return request(
        workspaceCodeSettingsPath,
        scope,
        (data) => parseWorkspaceCodeSettingsResponse(data),
      );
    },
    updateWorkspaceCodeSettings(input, scope = {}) {
      return request(
        workspaceCodeSettingsPath,
        { ...scope, method: "PATCH", body: updateWorkspaceCodeSettingsBody(input) },
        (data) => parseWorkspaceCodeSettingsResponse(data),
      );
    },
    listWorkspaceRepositories(scope = {}) {
      return request(
        workspaceRepositoriesPath,
        scope,
        (data) => WorkspaceRepositoryListSchema.parse(data),
      );
    },
    getEncryptionStatus(scope = {}) {
      return request(
        securityEncryption,
        scope,
        (data) => parseEncryptionStatusResponse(data),
      );
    },
    rotateWorkspaceDek(scope = {}) {
      return request(
        securityRotateDek,
        { ...scope, method: "POST" },
        (data) => parseEncryptionStatusResponse(data),
      );
    },
    listTokens(scope = {}) {
      return request(
        "/api/tokens",
        scope,
        (data) => AccessTokenListSchema.parse(data),
      );
    },
    createToken(input) {
      return request(
        "/api/tokens",
        {
          method: "POST",
          body: { name: input.name, expires_in_days: input.expiresInDays },
        },
        (data) => CreatedAccessTokenSchema.parse(data),
      );
    },
    revokeToken(id) {
      return request(() => `/api/tokens/${encodeURIComponent(id)}`, { method: "DELETE" });
    },
    listWebhooks(scope = {}) {
      return request(webhooksPath, scope, (data) => WebhookListSchema.parse(data));
    },
    createWebhook(input) {
      return request(
        webhooksPath,
        { method: "POST", body: createWebhookBody(input) },
        (data) => CreatedWebhookSchema.parse(data),
      );
    },
    updateWebhook(id, input) {
      return request(
        () => webhookPath(id),
        { method: "PATCH", body: updateWebhookBody(input) },
        (data) => WebhookSchema.parse(data),
      );
    },
    deleteWebhook(id) {
      return request(() => webhookPath(id), { method: "DELETE" });
    },
    testWebhook(id) {
      return request(
        () => `${webhookPath(id)}/test`,
        { method: "POST" },
        (data) => WebhookSchema.parse(data),
      );
    },
    async listMessagingBindings(scope = {}) {
      const { MessagingBindingsSchema } = await import("../../messaging-channels/message-drafts");
      return request("/api/me/messaging-bindings", scope, data => MessagingBindingsSchema.parse(data));
    },
    async previewMessagingBinding(code, scope = {}) {
      const { MessagingBindingPreviewSchema } = await import("../../messaging-channels/message-drafts");
      return request("/api/me/messaging-bindings/preview", { ...scope, method: "POST", body: { code } },
        data => MessagingBindingPreviewSchema.parse(data));
    },
    bindMessagingSender(code, scope = {}) {
      return request("/api/me/messaging-bindings", { ...scope, method: "POST", body: { code } });
    },
    removeMessagingBinding(id, scope = {}) {
      return request(() => `/api/me/messaging-bindings/${encodeURIComponent(id)}`, { ...scope, method: "DELETE" });
    },
    listMessagingChannels(agentId, scope = {}) {
      return request(
        () => withQuery(messagingChannelsPath, { agent_id: agentId }),
        scope,
        (data) => MessagingChannelListSchema.parse(data),
      );
    },
    upsertAgentMessagingChannel(agentId, provider, body, scope = {}) {
      return request(
        () => agentMessagingChannelPath(agentId, provider),
        { ...scope, method: "PUT", body: upsertMessagingChannelBody(body) },
        (data) => parseMessagingChannelResponse(data),
      );
    },
    startWeixinQR(agentId, scope = {}) {
      return request(
        () => agentWeixinQRPath(agentId),
        { ...scope, method: "POST" },
        (data) => parseWeixinQRSessionResponse(data),
      );
    },
    pollWeixinQR(agentId, sessionId, scope = {}) {
      return request(
        () => agentWeixinQRSessionPath(agentId, sessionId),
        scope,
        (data) => WeixinQRPollSchema.parse(data),
      );
    },
    deleteMessagingChannel(id, scope = {}) {
      return request(
        () => messagingChannelPath(id),
        { ...scope, method: "DELETE" },
      );
    },
    searchWorkspace(input, scope = {}) {
      return request(
        () => withQuery(searchPath, {
          q: input.q,
          category: input.category && input.category !== "all" ? input.category : undefined,
          limit: input.limit,
        }),
        scope,
        (data) => SearchWorkspaceResponseSchema.parse(data),
      );
    },
    getMemberOverview(userId, scope = {}) {
      return request(() => `/api/members/${encodeURIComponent(userId)}/overview`, scope, data => MemberOverviewSchema.parse(data));
    },
    listMembers(scope = {}, search?: string, group?: "members" | "guests") {
      return request(withQuery("/api/members", { q: search || undefined, group }), scope, (data, headers) => ({ ...MemberListSchema.parse(data), truncated: truncated(headers) }));
    },
    updateMemberRole(userId, role, scope = {}) {
      return request(
        () => `/api/members/${encodeURIComponent(userId)}`,
        { ...scope, method: "PATCH", body: { role } },
        (data) => MemberEnvelopeSchema.parse(data),
      );
    },
    removeMember(userId, scope = {}) {
      return request(() => `/api/members/${encodeURIComponent(userId)}`, { ...scope, method: "DELETE" });
    },
    signOutMember(userId, scope = {}) {
      return request(() => `/api/members/${encodeURIComponent(userId)}/sign-out`, { ...scope, method: "POST" });
    },
    getDepartureImpact(userId, scope = {}) {
      return request(() => `/api/members/${encodeURIComponent(userId)}/departure-impact`, scope, data => DepartureImpactSchema.parse(data));
    },
    getGuestProjects(userId, scope = {}) {
      return request(
        () => `/api/members/${encodeURIComponent(userId)}/projects`,
        scope,
        (data) => GuestProjectsSchema.parse(data),
      );
    },
    setGuestProjects(userId, projectIds, scope = {}) {
      return request(
        () => `/api/members/${encodeURIComponent(userId)}/projects`,
        { ...scope, method: "PUT", body: { project_ids: [...projectIds] } },
        (data) => GuestProjectsSchema.parse(data),
      );
    },
    listWorkspaceInvites(scope = {}) {
      return request("/api/workspace/invites", scope, (data, headers) => ({
        ...WorkspaceInviteListSchema.parse(data),
        truncated: truncated(headers),
      }));
    },
    createWorkspaceInvite(input, scope = {}) {
      return request(
        "/api/workspace/invites",
        {
          ...scope,
          method: "POST",
          body: {
            email: input.email ?? "",
            role: input.role,
            ...(input.expiresInDays !== undefined ? { expires_in_days: input.expiresInDays } : {}),
            ...(input.maxUses !== undefined ? { max_uses: input.maxUses } : {}),
            ...(input.projectIds?.length ? { project_ids: [...input.projectIds] } : {}),
          },
        },
        (data) => CreateWorkspaceInviteResponseSchema.parse(data),
      );
    },
    revokeWorkspaceInvite(id, scope = {}) {
      return request(() => `/api/workspace/invites/${encodeURIComponent(id)}`, { ...scope, method: "DELETE" });
    },
    getPublicInvite(token, scope = {}) {
      return request(
        () => `/api/invites/${encodeURIComponent(token)}`,
        { workspaceId: null, ...scope },
        (data) => PublicInviteEnvelopeSchema.parse(data),
      );
    },
    acceptInvite(token) {
      return request(
        () => `/api/invites/${encodeURIComponent(token)}/accept`,
        { method: "POST", workspaceId: null },
        (data) => AcceptInviteResponseSchema.parse(data),
      );
    },
    declineInvite(token) {
      return request(() => `/api/invites/${encodeURIComponent(token)}/decline`, { method: "POST", workspaceId: null });
    },
    listPersonalInvites(scope = {}) {
      return request("/api/me/invites", { ...scope, workspaceId: null }, data => PersonalInviteListSchema.parse(data));
    },
    acceptPersonalInvite(id) {
      return request(() => `/api/me/invites/${encodeURIComponent(id)}/accept`, { method: "POST", workspaceId: null },
        data => AcceptInviteResponseSchema.parse(data));
    },
    declinePersonalInvite(id) {
      return request(() => `/api/me/invites/${encodeURIComponent(id)}/decline`, { method: "POST", workspaceId: null });
    },
  } satisfies Partial<ApiClient>;
}
