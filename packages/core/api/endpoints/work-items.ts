import { ProjectActivityListSchema } from "../../activities/schema";
import { CollabTicketSchema } from "../collab-ticket";
import { IssueDependenciesSchema, IssueDependencyEdgesSchema } from "../../issues/dependencies-schema";
import { SubtaskGraphSchema } from "../../issues/dag-schema";
import { PendingReviewsSchema, ReviewListSchema } from "../../issues/reviews-schema";
import {
  createReviewLineCommentBody,
  parseReviewLineCommentResponse,
  ReviewDiffResponseSchema,
} from "../../reviews/schema";
import { PinSchema, PinListSchema } from "../../pins/schema";
import { StatusSchema, StatusListSchema } from "../../statuses/schema";
import { LabelSchema, LabelListSchema, labelBody } from "../../labels/schema";
import { IssueTypeListSchema, issueTypeBody, parseIssueTypeResponse } from "../../issue-types/schema";
import {
  createIssuePropertyBody, IssuePropertyListSchema, IssuePropertySchema, updateIssuePropertyBody,
} from "../../issue-properties/schema";
import { SavedIssueViewSchema, SavedIssueViewListSchema, savedIssueViewBody } from "../../issue-views/schema";
import { WorkflowSchema, WorkflowListSchema, parseWorkflowResponse, workflowBody } from "../../workflows/schema";
import {
  addProjectMemberBody, createProjectFolderBody, parseProjectMemberResponse, projectBody, ProjectArchiveResultSchema,
  ProjectFolderListSchema, ProjectFolderSchema, ProjectListSchema, ProjectMemberListSchema, ProjectProgressTrendSchema,
  ProjectSchema, ProjectSubscriptionSchema, ProjectWorkflowPreviewSchema, updateProjectFolderBody,
} from "../../projects/schema";
import { ProjectResourceSchema, ProjectResourceListSchema, addProjectResourceBody, updateProjectResourceBody } from "../../projects/resource-schema";
import {
  IssueDetailSchema, IssueListSchema, MovedIssueSchema, IssueChildrenSchema,
  BatchIssuesResultSchema, IssueSubscriptionResultSchema, IssueSubscriberManageResultSchema,
  IssueReactionsResponseSchema, IssueReadResultSchema,
  DelegatedIssueCreationSchema,
  batchIssuesBody, issueBody, issueListPath,
} from "../../issues/schema";
import {
  createIssueWakeupBody, DeleteWakeupResultSchema, parseWakeupResponse, updateWakeupBody, WakeupListSchema,
} from "../../issues/wakeups-schema";
import { parsePeerAskResponse, PeerAskListEnvelopeSchema } from "../../issues/peer-asks-schema";
import { IssueSummonListSchema, issueSummonBody, parseIssueSummonResponse } from "../../issues/summons-schema";
import {
  controlIssueEnvironmentBody, IssueEnvironmentListSchema, IssueEnvironmentLogsSchema,
} from "../../issues/environments-schema";
import {
  createIssueDeliverableBody,
  createIssueDeliverableVersionBody,
  DeleteIssueDeliverableResultSchema,
  IssueDeliverableListSchema,
  parseIssueDeliverableResponse,
} from "../../issues/deliverables-schema";
import type { ApiClient } from "../client-contract";
import { type RequestContext, truncated } from "../request";
import {
  statusPath, labelPath, issueTypesPath, issueTypePath, issuePropertiesPath, issuePropertyPath, issuePropertyValuePath,
  issueViewPath, workflowPath, projectPath, projectProgressPath,
  projectFoldersPath, projectFolderPath, resourcesPath,
  projectMembers, projectMember, projectSubscription,
  issuePath, pinsPath, reviewDiffPath, reviewLineCommentPath, reviewLineCommentsPath,
  issueEnvironmentsPath, issueEnvironmentsControlPath, issueEnvironmentLogsPath,
  issueDeliverablesPath, issueDeliverablePath, issueDeliverableVersionsPath,
  issuesBatchPath, issueDuplicatePath, issueReactionsPath, issueSubscribePath, issueSubscriberPath, issueReadPath, issueWakeupsPath, wakeupPath,
  issuePeerAsksPath, issuePeerAskReplyPath, issuePeerAskCancelPath,
} from "./paths";

/** Statuses, labels, workflows, projects and their resources, issues, reviews, pins, and saved issue views. */
export function workItemEndpoints({ request }: RequestContext) {
  return {
    listStatuses(scope = {}) {
      return request("/api/statuses", scope, (data) => StatusListSchema.parse(data));
    },
    createStatus({ name, category, color }) {
      return request("/api/statuses", { method: "POST", body: { name, category, color } }, (data) => StatusSchema.parse(data));
    },
    updateStatus(key, { name, color }) {
      return request(() => statusPath(key), { method: "PATCH", body: { name, color } }, (data) => StatusSchema.parse(data));
    },
    reorderStatuses({ category, keys }) {
      return request("/api/statuses/order", { method: "PUT", body: { category, keys } });
    },
    archiveStatus(key) {
      return request(() => statusPath(key), { method: "DELETE" });
    },
    listLabels(scope = {}) {
      return request("/api/labels", scope, (data) => LabelListSchema.parse(data));
    },
    createLabel(input) {
      return request("/api/labels", { method: "POST", body: labelBody(input) }, (data) => LabelSchema.parse(data));
    },
    updateLabel(id, input) {
      return request(() => labelPath(id), { method: "PATCH", body: labelBody(input) }, (data) => LabelSchema.parse(data));
    },
    deleteLabel(id) {
      return request(() => labelPath(id), { method: "DELETE" });
    },
    listIssueTypes(scope = {}) {
      return request(issueTypesPath, scope, (data) => IssueTypeListSchema.parse(data));
    },
    createIssueType(input, scope = {}) {
      return request(issueTypesPath, { ...scope, method: "POST", body: issueTypeBody(input) }, (data) => parseIssueTypeResponse(data));
    },
    updateIssueType(id, input, scope = {}) {
      return request(() => issueTypePath(id), { ...scope, method: "PATCH", body: issueTypeBody(input) }, (data) => parseIssueTypeResponse(data));
    },
    deleteIssueType(id, scope = {}) {
      return request(() => issueTypePath(id), { ...scope, method: "DELETE" });
    },
    listIssueProperties(scope = {}) {
      return request(issuePropertiesPath, scope, (data) => IssuePropertyListSchema.parse(data));
    },
    createIssueProperty(input, scope = {}) {
      return request(issuePropertiesPath, { ...scope, method: "POST", body: createIssuePropertyBody(input) },
        (data) => IssuePropertySchema.parse(data));
    },
    updateIssueProperty(id, input, scope = {}) {
      return request(() => issuePropertyPath(id), { ...scope, method: "PATCH", body: updateIssuePropertyBody(input) },
        (data) => IssuePropertySchema.parse(data));
    },
    reorderIssueProperties(ids, scope = {}) {
      return request(`${issuePropertiesPath}/reorder`, { ...scope, method: "POST", body: { ids } },
        (data) => IssuePropertyListSchema.parse(data));
    },
    archiveIssueProperty(id, scope = {}) {
      return request(() => `${issuePropertyPath(id)}/archive`, { ...scope, method: "POST" }, (data) => IssuePropertySchema.parse(data));
    },
    restoreIssueProperty(id, scope = {}) {
      return request(() => `${issuePropertyPath(id)}/restore`, { ...scope, method: "POST" }, (data) => IssuePropertySchema.parse(data));
    },
    setIssuePropertyValue(issueId, propertyId, value, scope = {}) {
      return request(() => issuePropertyValuePath(issueId, propertyId), { ...scope, method: "PUT", body: { value } },
        (data) => IssueDetailSchema.parse(data));
    },
    listWorkflows(scope = {}) {
      return request("/api/workflows", scope, (data) => WorkflowListSchema.parse(data));
    },
    getWorkflow(id, scope = {}) {
      return request(() => workflowPath(id), scope, (data) => WorkflowSchema.parse(data));
    },
    createWorkflow(input) {
      return request("/api/workflows", { method: "POST", body: workflowBody(input) }, (data) => WorkflowSchema.parse(data));
    },
    updateWorkflow(id, input) {
      return request(() => workflowPath(id), {
        method: "PUT", body: { ...workflowBody(input), remap: input.remap },
      }, (data) => WorkflowSchema.parse(data));
    },
    deleteWorkflow(id) {
      return request(() => workflowPath(id), { method: "DELETE" });
    },
    setDefaultWorkflow(id, scope = {}) {
      return request(() => `${workflowPath(id)}/default`, { ...scope, method: "POST" }, (data) => parseWorkflowResponse(data));
    },
    listProjects(scope = {}) {
      return request("/api/projects", scope, (data, headers) => ({ ...ProjectListSchema.parse(data), truncated: truncated(headers) }));
    },
    getProject(id, scope = {}) {
      return request(() => projectPath(id), scope, (data) => ProjectSchema.parse(data));
    },
    createProject(input) {
      return request("/api/projects", { method: "POST", body: projectBody(input) }, (data) => ProjectSchema.parse(data));
    },
    updateProject(id, input) {
      return request(() => projectPath(id), { method: "PATCH", body: projectBody(input) }, (data) => ProjectSchema.parse(data));
    },
    archiveProject(id, scope = {}) {
      return request(() => `${projectPath(id)}/archive`, { ...scope, method: "POST" }, (data) => ProjectArchiveResultSchema.parse(data));
    },
    restoreProject(id, scope = {}) {
      return request(() => `${projectPath(id)}/restore`, { ...scope, method: "POST" }, (data) => ProjectSchema.parse(data));
    },
    deleteProject(id, acknowledgement) {
      const query = acknowledgement ? `?acknowledge_public_tasks=${acknowledgement.tasks}&acknowledge_public_docs=${acknowledgement.docs}` : "";
      return request(() => projectPath(id) + query, { method: "DELETE" });
    },
    getProjectSubscription(projectId, scope = {}) {
      return request(() => projectSubscription(projectId), scope, (data) => ProjectSubscriptionSchema.parse(data));
    },
    subscribeProject(projectId, scope = {}) {
      return request(() => projectSubscription(projectId), { ...scope, method: "PUT" }, (data) => ProjectSubscriptionSchema.parse(data));
    },
    unsubscribeProject(projectId, scope = {}) {
      return request(() => projectSubscription(projectId), { ...scope, method: "DELETE" }, (data) => ProjectSubscriptionSchema.parse(data));
    },
    previewProjectWorkflow(id, workflowId, scope = {}) {
      return request(() => `${projectPath(id)}/workflow-preview?workflow_id=${encodeURIComponent(workflowId ?? "")}`,
        scope, (data) => ProjectWorkflowPreviewSchema.parse(data));
    },
    updateProjectWorkflow(id, { workflowId, remap }) {
      return request(() => `${projectPath(id)}/workflow`, {
        method: "PUT", body: { workflow_id: workflowId, remap },
      }, (data) => ProjectSchema.parse(data));
    },
    listProjectResources(projectId, scope = {}) {
      return request(() => resourcesPath(projectId), scope, (data, headers) => ({ ...ProjectResourceListSchema.parse(data), truncated: truncated(headers) }));
    },
    addProjectResource(projectId, input) {
      return request(() => resourcesPath(projectId), {
        method: "POST", body: addProjectResourceBody(input),
      }, (data) => ProjectResourceSchema.parse(data));
    },
    updateProjectResource(projectId, resourceId, input) {
      return request(() => `${resourcesPath(projectId)}/${encodeURIComponent(resourceId)}`, {
        method: "PATCH",
        body: updateProjectResourceBody(input),
      }, (data) => ProjectResourceSchema.parse(data));
    },
    removeProjectResource(projectId, resourceId) {
      return request(() => `${resourcesPath(projectId)}/${encodeURIComponent(resourceId)}`, { method: "DELETE" });
    },
    listProjectMembers(projectId, scope = {}) {
      return request(() => projectMembers(projectId), scope, (data) => ProjectMemberListSchema.parse(data));
    },
    listProjectActivities(projectId, scope = {}) {
      return request(
        () => `${projectPath(projectId)}/activities`,
        scope,
        (data, headers) => ({ ...ProjectActivityListSchema.parse(data), truncated: truncated(headers) }),
      );
    },
    getProjectProgress(projectId, scope = {}) {
      return request(() => projectProgressPath(projectId), scope, (data) => ProjectProgressTrendSchema.parse(data));
    },
    listProjectFolders(scope = {}) {
      return request(projectFoldersPath, scope, (data) => ProjectFolderListSchema.parse(data));
    },
    createProjectFolder(input, scope = {}) {
      return request(
        projectFoldersPath,
        { ...scope, method: "POST", body: createProjectFolderBody(input) },
        (data) => ProjectFolderSchema.parse(data),
      );
    },
    updateProjectFolder(id, input, scope = {}) {
      return request(
        () => projectFolderPath(id),
        { ...scope, method: "PATCH", body: updateProjectFolderBody(input) },
        (data) => ProjectFolderSchema.parse(data),
      );
    },
    reorderProjectFolders(folderIds, scope = {}) {
      return request(`${projectFoldersPath}/reorder`, { ...scope, method: "POST", body: { folder_ids: folderIds } });
    },
    deleteProjectFolder(id, scope = {}) {
      return request(() => projectFolderPath(id), { ...scope, method: "DELETE" });
    },
    addProjectMember(projectId, input, scope = {}) {
      const normalized = typeof input === "string" ? { userId: input } : input;
      return request(
        () => projectMembers(projectId),
        { ...scope, method: "POST", body: addProjectMemberBody(normalized) },
        (data) => parseProjectMemberResponse(data),
      );
    },
    removeProjectMember(projectId, userId, scope = {}) {
      return request(() => projectMember(projectId, userId), { ...scope, method: "DELETE" });
    },
    listIssues(input = {}, scope = {}) {
      return request(() => issueListPath(input), scope, (data) => IssueListSchema.parse(data));
    },
    getIssue(id, scope = {}) {
      return request(() => issuePath(id), scope, (data) => IssueDetailSchema.parse(data));
    },
    listIssueDependencies(id, scope = {}) {
      return request(() => `${issuePath(id)}/dependencies`, scope, data => IssueDependenciesSchema.parse(data));
    },
    listIssueDependenciesAmong(issueIds, scope = {}) {
      if (issueIds.length === 0) return Promise.resolve({ edges: [] });
      const params = new URLSearchParams({ issue_ids: issueIds.join(",") });
      return request(() => `/api/issues/dependencies?${params.toString()}`, scope, data => IssueDependencyEdgesSchema.parse(data));
    },
    addIssueDependency(id, blocker) {
      return request(() => `${issuePath(id)}/dependencies`, { method: "POST", body: { blocker } });
    },
    removeIssueDependency(id, blockerId) {
      return request(() => `${issuePath(id)}/dependencies/${encodeURIComponent(blockerId)}`, { method: "DELETE" });
    },
    async getMessageDraft(id, scope = {}) {
      const { MessageDraftSchema } = await import("../../messaging-channels/message-drafts");
      return request(() => `/api/message-drafts/${encodeURIComponent(id)}`, scope, data => MessageDraftSchema.parse(data));
    },
    confirmMessageDraft(id, input, scope = {}) {
      return request(() => `/api/message-drafts/${encodeURIComponent(id)}/confirm`,
        { ...scope, method: "POST", body: issueBody(input) }, data => IssueDetailSchema.parse(data));
    },
    discardMessageDraft(id, scope = {}) {
      return request(() => `/api/message-drafts/${encodeURIComponent(id)}/discard`, { ...scope, method: "POST", body: {} });
    },
    createIssue(input, scope = {}) {
      return request("/api/issues", { ...scope, method: "POST", body: issueBody(input) }, (data) => IssueDetailSchema.parse(data));
    },
    delegateIssueCreation({ agentId, projectId, prompt }, scope = {}) {
      return request("/api/issues/delegate", { ...scope, method: "POST", body: {
        agent_id: agentId, project_id: projectId, prompt,
      } }, data => DelegatedIssueCreationSchema.parse(data));
    },
    getIssueSubtaskGraph(id, scope = {}) {
      return request(() => `${issuePath(id)}/subtask-graph`, scope, (data) => SubtaskGraphSchema.parse(data));
    },
    listIssueReviews(id, { latestOnly, ...scope } = {}) {
      return request(() => `${issuePath(id)}/reviews?format=lean${latestOnly ? "&latest=1" : ""}`,scope,data=>ReviewListSchema.parse(data));
    },
    listMyReviews(scope = {}) {
      return request("/api/reviews/mine",scope,data=>PendingReviewsSchema.parse(data));
    },
    decideIssueReview(issueId,id,input) {
      return request(()=>`${issuePath(issueId)}/reviews/${encodeURIComponent(id)}/decision`,{method:"POST",
        body:{state:input.state,approve_only:input.approveOnly,reason:input.reason,back_status_key:input.backStatusKey}},data=>IssueDetailSchema.parse(data));
    },
    reassignIssueReview(issueId,id,reviewerId) {
      return request(()=>`${issuePath(issueId)}/reviews/${encodeURIComponent(id)}/reviewer`,{method:"POST",body:{reviewer_id:reviewerId}});
    },
    getReviewDiff(issueId, reviewId, { commentsOnly, ...scope } = {}) {
      return request(() => reviewDiffPath(issueId, reviewId) + (commentsOnly ? "?comments_only=1" : ""), scope, (data) => ReviewDiffResponseSchema.parse(data));
    },
    createReviewLineComment(issueId, reviewId, input, scope = {}) {
      return request(
        () => reviewLineCommentsPath(issueId, reviewId),
        { ...scope, method: "POST", body: createReviewLineCommentBody(input) },
        (data) => parseReviewLineCommentResponse(data),
      );
    },
    deleteReviewLineComment(issueId, reviewId, commentId, scope = {}) {
      return request(() => reviewLineCommentPath(issueId, reviewId, commentId), { ...scope, method: "DELETE" });
    },
    updateIssue(id, input) {
      const text = input.title !== undefined || input.description !== undefined || input.descriptionAttachmentIds !== undefined;
      return request(() => issuePath(id), { method: "PATCH", body: {
        ...issueBody(input), description_attachment_ids: input.descriptionAttachmentIds,
        revision: text ? input.revision : undefined,
        title_revision: text ? input.titleRevision : undefined,
        description_revision: text ? input.descriptionRevision : undefined,
      } }, (data) => IssueDetailSchema.parse(data));
    },
    issueCollabTicket(id, scope = {}) {
      return request(() => issuePath(id) + "/collab-ticket", { ...scope, method: "POST" }, data => CollabTicketSchema.parse(data));
    },
    deleteIssue(id) {
      return request(() => issuePath(id), { method: "DELETE" });
    },
    moveIssue(id, { statusKey, beforeId, afterId, reviewSummary, reviewCommentId, deferStart }, scope = {}) {
      return request(() => `${issuePath(id)}/move`, {
        ...scope, method: "POST", body: { status_key: statusKey, before_id: beforeId, after_id: afterId, review_summary: reviewSummary, review_comment_id: reviewCommentId, defer_start: deferStart },
      }, (data) => MovedIssueSchema.parse(data));
    },
    startDeferredIssue(id, scope = {}) {
      return request(() => `${issuePath(id)}/start`, { ...scope, method: "POST" }, (data) => IssueDetailSchema.parse(data));
    },
    listChildren(id, scope = {}) {
      return request(() => `${issuePath(id)}/children`, scope, (data, headers) => ({
        ...IssueChildrenSchema.parse(data),
        truncated: truncated(headers),
      }));
    },
    listIssueSummons(issueRef, scope = {}) {
      return request(() => `${issuePath(issueRef)}/summons`, scope, (data) => IssueSummonListSchema.parse(data));
    },
    summonIssueCollaborator(issueRef, input, scope = {}) {
      return request(
        () => `${issuePath(issueRef)}/summon`,
        { ...scope, method: "POST", body: issueSummonBody(input) },
        (data) => parseIssueSummonResponse(data),
      );
    },
    listIssueEnvironments(issueId, scope = {}) {
      return request(
        () => issueEnvironmentsPath(issueId),
        scope,
        (data) => IssueEnvironmentListSchema.parse(data),
      );
    },
    controlIssueEnvironment(issueId, input, scope = {}) {
      return request(
        () => issueEnvironmentsControlPath(issueId),
        { ...scope, method: "POST", body: controlIssueEnvironmentBody(input) },
      );
    },
    getIssueEnvironmentLogs(issueId, envId, scope = {}) {
      return request(
        () => issueEnvironmentLogsPath(issueId, envId),
        scope,
        (data) => IssueEnvironmentLogsSchema.parse(data),
      );
    },
    listIssueDeliverables(issueId, scope = {}) {
      return request(
        () => issueDeliverablesPath(issueId),
        scope,
        (data) => IssueDeliverableListSchema.parse(data),
      );
    },
    createIssueDeliverable(issueId, input, scope = {}) {
      return request(
        () => issueDeliverablesPath(issueId),
        { ...scope, method: "POST", body: createIssueDeliverableBody(input) },
        (data) => parseIssueDeliverableResponse(data),
      );
    },
    createIssueDeliverableVersion(issueId, deliverableId, input, scope = {}) {
      return request(
        () => issueDeliverableVersionsPath(issueId, deliverableId),
        { ...scope, method: "POST", body: createIssueDeliverableVersionBody(input) },
        (data) => parseIssueDeliverableResponse(data),
      );
    },
    deleteIssueDeliverable(issueId, deliverableId, scope = {}) {
      return request(
        () => issueDeliverablePath(issueId, deliverableId),
        { ...scope, method: "DELETE" },
        (data) => DeleteIssueDeliverableResultSchema.parse(data),
      );
    },
    batchIssues(input, scope = {}) {
      return request(
        issuesBatchPath,
        { ...scope, method: "POST", body: batchIssuesBody(input) },
        (data) => BatchIssuesResultSchema.parse(data),
      );
    },
    markIssueDuplicate(id, duplicateOf, scope = {}) {
      return request(
        () => issueDuplicatePath(id),
        { ...scope, method: "POST", body: { duplicate_of: duplicateOf } },
        (data) => IssueDetailSchema.parse(data),
      );
    },
    toggleIssueReaction(id, emoji, scope = {}) {
      return request(
        () => issueReactionsPath(id),
        { ...scope, method: "POST", body: { emoji } },
        (data) => IssueReactionsResponseSchema.parse(data),
      );
    },
    removeIssueReaction(id, emoji, scope = {}) {
      return request(
        () => `${issueReactionsPath(id)}/${encodeURIComponent(emoji)}`,
        { ...scope, method: "DELETE" },
        (data) => IssueReactionsResponseSchema.parse(data),
      );
    },
    setIssueSubscribed(id, subscribed, scope = {}) {
      return request(
        () => issueSubscribePath(id),
        { ...scope, method: "POST", body: { subscribed } },
        (data) => IssueSubscriptionResultSchema.parse(data),
      );
    },
    addIssueSubscriber(id, userId, scope = {}) {
      return request(
        () => issueSubscriberPath(id, userId),
        { ...scope, method: "PUT" },
        (data) => IssueSubscriberManageResultSchema.parse(data),
      );
    },
    removeIssueSubscriber(id, userId, scope = {}) {
      return request(
        () => issueSubscriberPath(id, userId),
        { ...scope, method: "DELETE" },
        (data) => IssueSubscriberManageResultSchema.parse(data),
      );
    },
    markIssueRead(id, scope = {}) {
      return request(
        () => issueReadPath(id),
        { ...scope, method: "POST" },
        (data) => IssueReadResultSchema.parse(data),
      );
    },
    listIssueWakeups(issueId, scope = {}) {
      return request(
        () => issueWakeupsPath(issueId),
        scope,
        (data) => WakeupListSchema.parse(data),
      );
    },
    createIssueWakeup(issueId, input, scope = {}) {
      return request(
        () => issueWakeupsPath(issueId),
        { ...scope, method: "POST", body: createIssueWakeupBody(input) },
        (data) => parseWakeupResponse(data),
      );
    },
    updateWakeup(id, input, scope = {}) {
      return request(
        () => wakeupPath(id),
        { ...scope, method: "PATCH", body: updateWakeupBody(input) },
        (data) => parseWakeupResponse(data),
      );
    },
    deleteWakeup(id, scope = {}) {
      return request(
        () => wakeupPath(id),
        { ...scope, method: "DELETE" },
        (data) => DeleteWakeupResultSchema.parse(data),
      );
    },
    listIssuePeerAsks(issueRef, scope = {}) {
      return request(
        () => issuePeerAsksPath(issueRef),
        scope,
        (data) => PeerAskListEnvelopeSchema.parse(data),
      );
    },
    replyIssuePeerAsk(issueRef, askId, { body }, scope = {}) {
      return request(
        () => issuePeerAskReplyPath(issueRef, askId),
        { ...scope, method: "POST", body: { body } },
        (data) => parsePeerAskResponse(data),
      );
    },
    cancelIssuePeerAsk(issueRef, askId, scope = {}) {
      return request(
        () => issuePeerAskCancelPath(issueRef, askId),
        { ...scope, method: "POST", body: {} },
        (data) => parsePeerAskResponse(data),
      );
    },
    listPins(scope = {}) {
      return request(pinsPath, scope, (data) => PinListSchema.parse(data));
    },
    createPin({ itemType, itemId }) {
      return request(pinsPath, { method: "POST", body: { item_type: itemType, item_id: itemId } }, (data) => PinSchema.parse(data));
    },
    deletePin(itemType, itemId) {
      return request(() => `${pinsPath}/${encodeURIComponent(itemType)}/${encodeURIComponent(itemId)}`, { method: "DELETE" });
    },
    reorderPins(ids) {
      return request(`${pinsPath}/order`, { method: "PUT", body: { ids } }, (data) => PinListSchema.parse(data));
    },
    listIssueViews(projectId, { includeCounts, ...scope } = {}) {
      return request(() => {
        const params = new URLSearchParams();
        if (projectId !== undefined) params.set("project_id", projectId);
        if (includeCounts) params.set("include_counts", "1");
        const query = params.toString();
        return query ? `/api/issue-views?${query}` : "/api/issue-views";
      }, scope, (data) => SavedIssueViewListSchema.parse(data));
    },
    getIssueView(id, scope = {}) {
      return request(() => issueViewPath(id), scope, (data) => SavedIssueViewSchema.parse(data));
    },
    createIssueView(input) {
      return request("/api/issue-views", { method: "POST", body: savedIssueViewBody(input) }, (data) => SavedIssueViewSchema.parse(data));
    },
    updateIssueView(id, input) {
      return request(() => issueViewPath(id), { method: "PATCH", body: savedIssueViewBody(input) }, (data) => SavedIssueViewSchema.parse(data));
    },
    deleteIssueView(id) {
      return request(() => issueViewPath(id), { method: "DELETE" });
    },
  } satisfies Partial<ApiClient>;
}
