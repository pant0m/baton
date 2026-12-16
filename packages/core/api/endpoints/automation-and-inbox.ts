import { PublishedPluginPagesSchema, IssueAggregateSchema, PluginDataSchema, PluginUIPreviewSchema } from "../../plugins/pages";
import {
  AutopilotListSchema,
  AutopilotRunListSchema,
  createAutopilotBody,
  CronPreviewSchema,
  parseAutopilotResponse,
  parseAutopilotRunResponse,
  updateAutopilotBody,
} from "../../autopilots/schema";
import { InboxArchiveAllResultSchema, InboxCountSchema, InboxListSchema, IssueSnoozeResultSchema } from "../../inbox/schema";
import {
  AgentPluginListSchema,
  createPluginBody,
  installGitPluginBody,
  installPluginTemplateBody,
  parseAgentPluginResponse,
  parseGitPluginPreviewResponse,
  parsePluginResponse,
  PluginCatalogSchema,
  PluginListSchema,
  previewGitPluginBody,
  syncGitPluginBody,
  updatePluginBody,
} from "../../plugins/schema";
import {
  IssuePullRequestListSchema,
  linkIssuePullRequestBody,
  parseIssuePullRequestResponse,
} from "../../pull-requests/schema";
import {
  createQuickActionBody,
  parseQuickActionResponse,
  QuickActionListSchema,
  RunQuickActionResultSchema,
  updateQuickActionBody,
} from "../../quick-actions/schema";
import type { ApiClient } from "../client-contract";
import { type RequestContext, withQuery } from "../request";
import {
  agentPluginsPath,
  autopilotCronPreviewPath,
  autopilotPath,
  autopilotsPath,
  inboxItemPath,
  inboxPath,
  issuePullRequestsPath,
  issueSnoozePath,
  issueUnsnoozePath,
  pluginCatalogPath,
  pluginInstallGitPath,
  pluginInstallTemplatePath,
  pluginPath,
  pluginPreviewGitPath,
  pluginsPath,
  pluginSyncGitPath,
  pluginPreviewUIPath,
  pluginUIPath,
  quickActionPath,
  quickActionsPath,
} from "./paths";

/** Inbox, plugins, issue pull requests, quick actions, and autopilots. */
export function automationAndInboxEndpoints({ request }: RequestContext) {
  return {
    listInbox(tab, scope = {}) {
      return request(
        () => withQuery(inboxPath, { tab }),
        scope,
        (data) => InboxListSchema.parse(data),
      );
    },
    getInboxCount(scope = {}) {
      return request(`${inboxPath}/count`, scope, data => InboxCountSchema.parse(data));
    },
    markInboxRead(id, scope = {}) {
      return request(() => `${inboxItemPath(id)}/read`, { ...scope, method: "POST" });
    },
    markInboxUnread(id, scope = {}) {
      return request(() => `${inboxItemPath(id)}/unread`, { ...scope, method: "POST" });
    },
    markAllInboxRead(scope = {}) {
      return request(`${inboxPath}/read-all`, { ...scope, method: "POST" });
    },
    archiveAllInbox(input, scope = {}) {
      return request(`${inboxPath}/archive-all`, { ...scope, method: "POST", body: { tab: input.tab, ids: input.ids } },
        data => InboxArchiveAllResultSchema.parse(data));
    },
    archiveInboxItem(id, scope = {}) {
      return request(() => `${inboxItemPath(id)}/archive`, { ...scope, method: "POST" });
    },
    unarchiveInboxItem(id, scope = {}) {
      return request(() => `${inboxItemPath(id)}/unarchive`, { ...scope, method: "POST" });
    },
    snoozeInboxItem(id, snoozedUntil, scope = {}) {
      return request(
        () => `${inboxItemPath(id)}/snooze`,
        { ...scope, method: "POST", body: { until: snoozedUntil } },
      );
    },
    unsnoozeInboxItem(id, scope = {}) {
      return request(() => `${inboxItemPath(id)}/unsnooze`, { ...scope, method: "POST" });
    },
    snoozeIssue(idOrIdentifier, snoozedUntil, scope = {}) {
      return request(
        () => issueSnoozePath(idOrIdentifier),
        { ...scope, method: "POST", body: { until: snoozedUntil } },
        (data) => IssueSnoozeResultSchema.parse(data),
      );
    },
    unsnoozeIssue(idOrIdentifier, scope = {}) {
      return request(
        () => issueUnsnoozePath(idOrIdentifier),
        { ...scope, method: "POST", body: {} },
        (data) => IssueSnoozeResultSchema.parse(data),
      );
    },
    listPluginPages(scope = {}) {
      return request(`${pluginsPath}/pages`, scope, data => PublishedPluginPagesSchema.parse(data));
    },
    getPluginData(pluginId, key, projectId, scope = {}) {
      return request(() => withQuery(`${pluginPath(pluginId)}/data/${encodeURIComponent(key)}`, { project_id: projectId }), scope, data => PluginDataSchema.parse(data));
    },
    aggregateIssues(input, scope = {}) {
      return request(() => withQuery("/api/issues/aggregate", {
        group_by: input.groupBy, project_id: input.projectId,
        filters: input.filters ? JSON.stringify(input.filters) : undefined,
      }), scope, data => IssueAggregateSchema.parse(data));
    },
    listPlugins(scope = {}) {
      return request(pluginsPath, scope, (data) => PluginListSchema.parse(data));
    },
    getPlugin(id, scope = {}) {
      return request(() => pluginPath(id), scope, (data) => parsePluginResponse(data));
    },
    listPluginCatalog(scope = {}) {
      return request(pluginCatalogPath, scope, (data) => PluginCatalogSchema.parse(data));
    },
    installPluginTemplate(input, scope = {}) {
      return request(
        pluginInstallTemplatePath,
        { ...scope, method: "POST", body: installPluginTemplateBody(input) },
        (data) => parsePluginResponse(data),
      );
    },
    previewGitPlugin(input, scope = {}) {
      return request(
        pluginPreviewGitPath,
        { ...scope, method: "POST", body: previewGitPluginBody(input) },
        (data) => parseGitPluginPreviewResponse(data),
      );
    },
    installGitPlugin(input, scope = {}) {
      return request(
        pluginInstallGitPath,
        { ...scope, method: "POST", body: installGitPluginBody(input) },
        (data) => parsePluginResponse(data),
      );
    },
    syncGitPlugin(id, options = {}, scope = {}) {
      return request(
        () => pluginSyncGitPath(id),
        { ...scope, method: "POST", body: syncGitPluginBody(options) },
        (data) => parsePluginResponse(data),
      );
    },
    createPlugin(input, scope = {}) {
      return request(
        pluginsPath,
        { ...scope, method: "POST", body: createPluginBody(input) },
        (data) => parsePluginResponse(data),
      );
    },
    updatePlugin(id, input, scope = {}) {
      return request(
        () => pluginPath(id),
        { ...scope, method: "PATCH", body: updatePluginBody(input) },
        (data) => parsePluginResponse(data),
      );
    },
    deletePlugin(id, scope = {}) {
      return request(() => pluginPath(id), { ...scope, method: "DELETE" });
    },
    previewPluginUI({ pluginId, content }, scope = {}) {
      return request(pluginPreviewUIPath, { ...scope, method: "POST", body: { content, ...(pluginId ? { plugin_id: pluginId } : {}) } },
        data => PluginUIPreviewSchema.parse(data));
    },
    replacePluginUI(id, { content, confirmPages }, scope = {}) {
      return request(() => pluginUIPath(id), { ...scope, method: "PUT", body: { content, confirm_pages: confirmPages ?? false } },
        data => parsePluginResponse(data));
    },
    listAgentPlugins(agentId, scope = {}) {
      return request(
        () => agentPluginsPath(agentId),
        scope,
        (data) => AgentPluginListSchema.parse(data),
      );
    },
    setAgentPlugin(agentId, pluginId, enabled, scope = {}) {
      return request(
        () => `${agentPluginsPath(agentId)}/${encodeURIComponent(pluginId)}`,
        { ...scope, method: "PUT", body: { enabled } },
        (data) => parseAgentPluginResponse(data),
      );
    },
    removeAgentPlugin(agentId, pluginId, scope = {}) {
      return request(
        () => `${agentPluginsPath(agentId)}/${encodeURIComponent(pluginId)}`,
        { ...scope, method: "DELETE" },
      );
    },
    listIssuePullRequests(issueId, scope = {}) {
      return request(
        () => issuePullRequestsPath(issueId),
        scope,
        (data) => IssuePullRequestListSchema.parse(data),
      );
    },
    linkIssuePullRequest(issueId, input, scope = {}) {
      return request(
        () => issuePullRequestsPath(issueId),
        { ...scope, method: "POST", body: linkIssuePullRequestBody(input) },
        (data) => parseIssuePullRequestResponse(data),
      );
    },
    unlinkIssuePullRequest(issueId, prId, scope = {}) {
      return request(
        () => `${issuePullRequestsPath(issueId)}/${encodeURIComponent(prId)}`,
        { ...scope, method: "DELETE" },
      );
    },
    listQuickActions(scope = {}) {
      return request(quickActionsPath, scope, (data) => QuickActionListSchema.parse(data));
    },
    createQuickAction(input, scope = {}) {
      return request(
        quickActionsPath,
        { ...scope, method: "POST", body: createQuickActionBody(input) },
        (data) => parseQuickActionResponse(data),
      );
    },
    updateQuickAction(id, input, scope = {}) {
      return request(
        () => quickActionPath(id),
        { ...scope, method: "PATCH", body: updateQuickActionBody(input) },
        (data) => parseQuickActionResponse(data),
      );
    },
    deleteQuickAction(id, scope = {}) {
      return request(() => quickActionPath(id), { ...scope, method: "DELETE" });
    },
    runQuickAction(id, issueId, scope = {}) {
      return request(
        () => `/api/issues/${encodeURIComponent(issueId)}/quick-actions/${encodeURIComponent(id)}/run`,
        { ...scope, method: "POST" },
        (data) => RunQuickActionResultSchema.parse(data),
      );
    },
    listAutopilots(scope = {}) {
      return request(autopilotsPath, scope, (data) => AutopilotListSchema.parse(data));
    },
    createAutopilot(input, scope = {}) {
      return request(
        autopilotsPath,
        { ...scope, method: "POST", body: createAutopilotBody(input) },
        (data) => parseAutopilotResponse(data),
      );
    },
    updateAutopilot(id, input, scope = {}) {
      return request(
        () => autopilotPath(id),
        { ...scope, method: "PATCH", body: updateAutopilotBody(input) },
        (data) => parseAutopilotResponse(data),
      );
    },
    deleteAutopilot(id, scope = {}) {
      return request(() => autopilotPath(id), { ...scope, method: "DELETE" });
    },
    triggerAutopilot(id, scope = {}) {
      return request(
        () => `${autopilotPath(id)}/trigger`,
        { ...scope, method: "POST" },
        (data) => parseAutopilotRunResponse(data),
      );
    },
    listAutopilotRuns(id, scope = {}) {
      return request(
        () => `${autopilotPath(id)}/runs`,
        scope,
        (data) => AutopilotRunListSchema.parse(data),
      );
    },
    previewAutopilotCron(expression, timezone, scope = {}) {
      return request(
        () => withQuery(autopilotCronPreviewPath, { expr: expression, tz: timezone }),
        scope,
        (data) => CronPreviewSchema.parse(data),
      );
    },
  } satisfies Partial<ApiClient>;
}
