import { agentSkillMCPEndpoints } from "./endpoints/agents-skills-mcp";
import { authAndWorkspaceEndpoints } from "./endpoints/auth-and-workspace";
import { automationAndInboxEndpoints } from "./endpoints/automation-and-inbox";
import { collaborationEndpoints } from "./endpoints/collaboration";
import { docEndpoints } from "./endpoints/docs";
import { runtimeAndRunEndpoints } from "./endpoints/runtimes-and-runs";
import { workItemEndpoints } from "./endpoints/work-items";
import { createRequestContext, type ApiClientOptions } from "./request";
import type { ApiClient } from "./client-contract";

export type {
  ApiClient, CreateTokenInput, CreateWorkspaceInput, DeleteAccountInput, RunExportFormat, UpdateMeInput, UpdateWorkspaceInput,
} from "./client-contract";
export type { ApiClientOptions, RequestScope, WriteScope } from "./request";

/**
 * Builds the API client from the domain endpoint modules in `./endpoints`. Every read method takes an optional
 * trailing `RequestScope`; query functions pass the workspace of their query key and the query's abort signal.
 */
export function createApiClient(options: ApiClientOptions): ApiClient {
  const context = createRequestContext(options);
  return {
    baseUrl: context.baseUrl,
    getWorkspaceId: context.getWorkspaceId,
    ...authAndWorkspaceEndpoints(context),
    ...workItemEndpoints(context),
    ...collaborationEndpoints(context),
    ...docEndpoints(context),
    ...runtimeAndRunEndpoints(context),
    ...agentSkillMCPEndpoints(context),
    ...automationAndInboxEndpoints(context),
  };
}
