import { AgentWorkloadListSchema } from "../../agents/schema";
import { DashboardSummarySchema } from "../../dashboard/schema";
import {
  BrowseDirsResponseSchema, createRuntimeProfileBody, DaemonSetupTokenResponseSchema,
  DeleteRuntimeProfileResultSchema, DeleteRuntimeResultSchema, LocalSkillScanSchema,
  parseRuntimeProfileResponse, RuntimeListSchema, RuntimeMetricsSchema, RuntimeModelListSchema,
  RuntimeProfileListSchema, RuntimeProviderListSchema, RuntimeRateLimitListSchema, updateRuntimeProfileBody,
  updateRuntimeSharingBody, upsertRuntimeRateLimitsBody,
} from "../../runtimes/schema";
import {
  RunSchema, RunCompareSchema, RunListSchema, RunEventPageSchema, RunUsageListSchema, RunInputListSchema,
  FallbackRunInputResultSchema, RunTranscriptPurgeSchema,
} from "../../runs/schema";
import {
  IssueUsageSchema, ModelPricingListSchema, parseModelPricingResponse, upsertModelPricingBody,
  UsageBudgetSchema, UsageSummarySchema,
} from "../../usage/schema";
import type { ApiClient } from "../client-contract";
import { type RequestContext, withQuery } from "../request";
import {
  agentsPath, dashboardSummary, issuePath, runPath, runsPath, runtimeMetrics, runtimePath,
  runtimeProfilePath, runtimeProfilesPath, runtimeRateLimits, runtimesPath, usageModelPricing,
  usageModelPricingById,
} from "./paths";

/** Runtimes, runs and their events, inputs, and usage, budgets, and agent workload. */
export function runtimeAndRunEndpoints({ request, requestText }: RequestContext) {
  return {
    listRuntimes(scope = {}) {
      return request(runtimesPath, scope, data => RuntimeListSchema.parse(data));
    },
    listRuns({ issueId, agentId, status, cursor, limit } = {}, scope = {}) {
      return request(() => withQuery(runsPath, { issue_id: issueId, agent_id: agentId, status, cursor, limit }),
        scope, data => RunListSchema.parse(data));
    },
    listIssueRuns(issueRef, { agentId, status, cursor, limit, includeDescendants } = {}, scope = {}) {
      return request(() => withQuery(`${issuePath(issueRef)}/runs`, {
        agent_id: agentId, status, cursor, limit,
        include_descendants: includeDescendants ? "true" : undefined,
      }), scope, data => RunListSchema.parse(data));
    },
    getRun(id, scope = {}) {
      return request(() => runPath(id), scope, data => RunSchema.parse(data));
    },
    cancelRun(id, scope = {}) {
      return request(() => `${runPath(id)}/cancel`, { ...scope, method: "POST" }, data => RunSchema.parse(data));
    },
    retryRun(id, scope = {}) {
      return request(() => `${runPath(id)}/retry`, { ...scope, method: "POST" }, data => RunSchema.parse(data));
    },
    purgeRunTranscript(id, scope = {}) {
      return request(() => `${runPath(id)}/purge-transcript`, { ...scope, method: "POST" },
        data => RunTranscriptPurgeSchema.parse(data));
    },
    listRunEvents(id, { afterSeq, limit } = {}, scope = {}) {
      return request(() => withQuery(`${runPath(id)}/events`, { after_seq: afterSeq, limit }),
        scope, data => RunEventPageSchema.parse(data));
    },
    listRunInputs(id, scope = {}) {
      return request(() => `${runPath(id)}/inputs`, scope, data => RunInputListSchema.parse(data));
    },
    fallbackRunInput(runId, inputId, scope = {}) {
      return request(() => `${runPath(runId)}/inputs/${encodeURIComponent(inputId)}/fallback`,
        { ...scope, method: "POST" }, data => FallbackRunInputResultSchema.parse(data));
    },
    getRunUsage(id, scope = {}) {
      return request(() => `${runPath(id)}/usage`, scope, data => RunUsageListSchema.parse(data));
    },
    compareRuns(leftRunId, rightRunId, scope = {}) {
      return request(
        () => withQuery(`${runsPath}/compare`, { left: leftRunId, right: rightRunId }),
        scope,
        data => RunCompareSchema.parse(data),
      );
    },
    exportRun(id, format, { language, ...scope } = {}) {
      return requestText(() => withQuery(`${runPath(id)}/export`, { format, language }), scope);
    },
    browseRuntimeDirs(runtimeId, path) {
      return request(() => `${runtimePath(runtimeId)}/browse-dirs`, { method: "POST", body: { path } },
        data => BrowseDirsResponseSchema.parse(data));
    },
    listRuntimeLocalSkills(runtimeId, scope = {}) {
      return request(() => `${runtimePath(runtimeId)}/local-skills`, scope, data => LocalSkillScanSchema.parse(data));
    },
    listRuntimeModels(runtimeId, { refresh } = {}, scope = {}) {
      return request(() => withQuery(`${runtimePath(runtimeId)}/models`, { refresh: refresh || undefined }), scope,
        data => RuntimeModelListSchema.parse(data));
    },
    listRuntimeProviders(runtimeId, { refresh } = {}, scope = {}) {
      return request(() => withQuery(`${runtimePath(runtimeId)}/providers`, { refresh: refresh || undefined }), scope,
        data => RuntimeProviderListSchema.parse(data));
    },
    deleteRuntime(runtimeId, scope = {}) {
      return request(() => runtimePath(runtimeId), { ...scope, method: "DELETE" }, data => DeleteRuntimeResultSchema.parse(data));
    },
    renameRuntimeMachine(runtimeId, machineName, scope = {}) {
      return request(() => runtimePath(runtimeId), { ...scope, method: "PATCH", body: { machine_name: machineName } },
        data => RuntimeListSchema.parse(data));
    },
    updateRuntimeSharing(runtimeId, input, scope = {}) {
      return request(() => `${runtimePath(runtimeId)}/sharing`, { ...scope, method: "PUT", body: updateRuntimeSharingBody(input) },
        data => RuntimeListSchema.parse(data));
    },
    createDaemonSetupToken(scope = {}) {
      return request(
        "/api/daemon/setup-tokens",
        { ...scope, method: "POST" },
        data => DaemonSetupTokenResponseSchema.parse(data),
      );
    },
    listRuntimeProfiles(scope = {}) {
      return request(runtimeProfilesPath, scope, data => RuntimeProfileListSchema.parse(data));
    },
    createRuntimeProfile(input, scope = {}) {
      return request(
        runtimeProfilesPath,
        { ...scope, method: "POST", body: createRuntimeProfileBody(input) },
        data => parseRuntimeProfileResponse(data),
      );
    },
    updateRuntimeProfile(id, input, scope = {}) {
      return request(
        () => runtimeProfilePath(id),
        { ...scope, method: "PATCH", body: updateRuntimeProfileBody(input) },
        data => parseRuntimeProfileResponse(data),
      );
    },
    deleteRuntimeProfile(id, scope = {}) {
      return request(
        () => runtimeProfilePath(id),
        { ...scope, method: "DELETE" },
        data => DeleteRuntimeProfileResultSchema.parse(data),
      );
    },
    getDashboardSummary({ range, projectId } = {}, scope = {}) {
      return request(
        () => withQuery(dashboardSummary, { range, project_id: projectId || undefined }),
        scope,
        data => DashboardSummarySchema.parse(data),
      );
    },
    getRuntimeMetrics(runtimeId, { days, scope: metricScope } = {}, scope = {}) {
      return request(
        () => withQuery(runtimeMetrics(runtimeId), { days, scope: metricScope }),
        scope,
        data => RuntimeMetricsSchema.parse(data),
      );
    },
    upsertRuntimeRateLimits(runtimeId, input, scope = {}) {
      return request(
        () => runtimeRateLimits(runtimeId),
        { ...scope, method: "PUT", body: upsertRuntimeRateLimitsBody(input) },
        data => RuntimeRateLimitListSchema.parse(data),
      );
    },
    getUsageSummary({ range, scope }, options = {}) {
      return request(() => withQuery("/api/usage/summary", { range, scope }), options, data => UsageSummarySchema.parse(data));
    },
    getUsageBudget(scope = {}) {
      return request("/api/usage/budget", scope, data => UsageBudgetSchema.parse(data));
    },
    updateUsageBudget({ period, tokenLimit, costUsdLimit }, scope = {}) {
      return request("/api/usage/budget", {
        ...scope, method: "PUT", body: { period, token_limit: tokenLimit, cost_usd_limit: costUsdLimit },
      }, data => UsageBudgetSchema.parse(data));
    },
    listModelPricing(scope = {}) {
      return request(usageModelPricing, scope, data => ModelPricingListSchema.parse(data));
    },
    upsertModelPricing(input, scope = {}) {
      return request(
        usageModelPricing,
        { ...scope, method: "PUT", body: upsertModelPricingBody(input) },
        data => parseModelPricingResponse(data),
      );
    },
    deleteModelPricing(id, scope = {}) {
      return request(() => usageModelPricingById(id), { ...scope, method: "DELETE" });
    },
    getAgentWorkload(scope = {}) {
      return request(`${agentsPath}/workload`, scope, data => AgentWorkloadListSchema.parse(data));
    },
    getIssueUsage(issueRef, { includeDescendants, ...scope } = {}) {
      return request(
        () => withQuery(`${issuePath(issueRef)}/usage`, {
          include_descendants: includeDescendants ? "true" : undefined,
        }),
        scope,
        data => IssueUsageSchema.parse(data),
      );
    },
  } satisfies Partial<ApiClient>;
}
