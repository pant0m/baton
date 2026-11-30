import { MemberListSchema } from "../../members/schema";
import {
  CreatedWebhookSchema, createWebhookBody, updateWebhookBody, WebhookListSchema, WebhookSchema,
} from "../../webhooks/schema";
import {
  AccessTokenListSchema, AuthProvidersSchema, AuthSessionListSchema, CreatedAccessTokenSchema, MeSchema,
  RevokeOtherSessionsSchema, SendCodeSchema, VerifyCodeSchema, WorkspaceSchema,
} from "../schema";
import type { ApiClient } from "../client-contract";
import { type RequestContext, truncated } from "../request";
import { webhookPath, webhooksPath } from "./paths";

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
      return request("/api/auth/logout", { method: "POST" });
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
      const body: Record<string, string> = {};
      if (input.name !== undefined) body.name = input.name;
      if (input.aboutMe !== undefined) body.about_me = input.aboutMe;
      return request(
        "/api/me",
        { method: "PATCH", body },
        (data) => updateNameResponseSchema.parse(data),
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
    updateWorkspace({ name }) {
      return request("/api/workspace", { method: "PATCH", body: { name } }, (data) => WorkspaceSchema.parse(data));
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
    listMembers(scope = {}) {
      return request("/api/members", scope, (data, headers) => ({ ...MemberListSchema.parse(data), truncated: truncated(headers) }));
    },
  } satisfies Partial<ApiClient>;
}
