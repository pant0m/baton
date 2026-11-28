import { MemberListSchema } from "../../members/schema";
import { AccessTokenListSchema, CreatedAccessTokenSchema, MeSchema, SendCodeSchema, VerifyCodeSchema, WorkspaceSchema } from "../schema";
import type { ApiClient } from "../client-contract";
import { type RequestContext, truncated } from "../request";

const updateNameResponseSchema = MeSchema.pick({ user: true });

/** Sign-in, the signed-in account, workspaces, access tokens, and workspace members. */
export function authAndWorkspaceEndpoints({ request }: RequestContext) {
  return {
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
    listMembers(scope = {}) {
      return request("/api/members", scope, (data, headers) => ({ ...MemberListSchema.parse(data), truncated: truncated(headers) }));
    },
  } satisfies Partial<ApiClient>;
}
