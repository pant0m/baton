import { MemberListSchema, type Member } from "../members/schema";
import { z } from "zod";
import { ActivityListSchema, type ActivityList } from "../activities/schema";
import { IssueAttachmentListSchema, type Attachment, type IssueAttachmentList } from "../attachments/schema";
import { upload, type UploadAttachmentOptions, type UploadRequest } from "../attachments/upload";
import { CommentSchema, CommentListSchema, type Comment, type CommentList, type CreateCommentInput, type UpdateCommentInput } from "../comments/schema";
import { PinSchema, PinListSchema, type Pin, type PinList, type CreatePinInput, type PinItemType } from "../pins/schema";
import { ApiError, parseErrorDetails } from "./errors";
import {
  StatusSchema, StatusListSchema, type Status, type CreateStatusInput, type UpdateStatusInput, type ReorderStatusesInput,
} from "../statuses/schema";
import {
  WorkflowSchema, WorkflowListSchema, workflowBody, type Workflow, type CreateWorkflowInput, type UpdateWorkflowInput,
} from "../workflows/schema";
import {
  ProjectSchema, ProjectListSchema, ProjectWorkflowPreviewSchema, projectBody, type Project, type ProjectWorkflowPreview,
  type CreateProjectInput, type UpdateProjectInput, type UpdateProjectWorkflowInput,
} from "../projects/schema";
import {
  ProjectResourceSchema, ProjectResourceListSchema, addProjectResourceBody,
  type ProjectResource, type AddProjectResourceInput, type UpdateProjectResourceInput,
} from "../projects/resource-schema";
import {
  IssueDetailSchema, IssueListSchema, MovedIssueSchema, IssueChildrenSchema, issueBody, issueListPath,
  type IssueDetail, type IssueList, type MovedIssue, type IssueChildren, type ListIssuesInput,
  type CreateIssueInput, type UpdateIssueInput, type MoveIssueInput,
} from "../issues/schema";
import {
  AccessTokenListSchema,
  CreatedAccessTokenSchema,
  ErrorResponseSchema,
  MeSchema,
  SendCodeSchema,
  VerifyCodeSchema,
  WorkspaceSchema,
  type AccessToken,
  type CreatedAccessToken,
  type Me,
  type SendCodeResult,
  type User,
  type VerifyCodeResult,
  type Workspace,
} from "./schema";

export interface ApiClientOptions {
  baseUrl: string;
  fetch?: typeof fetch;
  XMLHttpRequestImpl?: new () => UploadRequest;
  getWorkspaceId?: () => string | null;
  getCsrfToken?: () => string | null;
}

export interface CreateWorkspaceInput {
  name: string;
  slug: string;
  issuePrefix?: string;
}

export interface CreateTokenInput {
  name: string;
  expiresInDays: 30 | 90 | 365 | null;
}

export interface ApiClient {
  sendCode(email: string): Promise<SendCodeResult>;
  verifyCode(email: string, code: string): Promise<VerifyCodeResult>;
  logout(): Promise<void>;
  getMe(): Promise<Me>;
  updateName(name: string): Promise<{ user: User }>;
  createWorkspace(input: CreateWorkspaceInput): Promise<Workspace>;
  listTokens(): Promise<{ tokens: AccessToken[] }>;
  createToken(input: CreateTokenInput): Promise<CreatedAccessToken>;
  revokeToken(id: string): Promise<void>;
  listMembers(): Promise<{ members: Member[] }>;
  listStatuses(): Promise<{ statuses: Status[] }>;
  createStatus(input: CreateStatusInput): Promise<Status>;
  updateStatus(key: string, input: UpdateStatusInput): Promise<Status>;
  reorderStatuses(input: ReorderStatusesInput): Promise<void>;
  archiveStatus(key: string): Promise<void>;
  listWorkflows(): Promise<{ workflows: Workflow[] }>;
  getWorkflow(id: string): Promise<Workflow>;
  createWorkflow(input: CreateWorkflowInput): Promise<Workflow>;
  updateWorkflow(id: string, input: UpdateWorkflowInput): Promise<Workflow>;
  deleteWorkflow(id: string): Promise<void>;
  listProjects(): Promise<{ projects: Project[] }>;
  getProject(id: string): Promise<Project>;
  createProject(input: CreateProjectInput): Promise<Project>;
  updateProject(id: string, input: UpdateProjectInput): Promise<Project>;
  deleteProject(id: string): Promise<void>;
  previewProjectWorkflow(id: string, workflowId: string | null): Promise<ProjectWorkflowPreview>;
  updateProjectWorkflow(id: string, input: UpdateProjectWorkflowInput): Promise<Project>;
  listProjectResources(projectId: string): Promise<{ resources: ProjectResource[] }>;
  addProjectResource(projectId: string, input: AddProjectResourceInput): Promise<ProjectResource>;
  updateProjectResource(projectId: string, resourceId: string, input: UpdateProjectResourceInput): Promise<ProjectResource>;
  removeProjectResource(projectId: string, resourceId: string): Promise<void>;
  listIssues(input?: ListIssuesInput): Promise<IssueList>;
  getIssue(idOrIdentifier: string): Promise<IssueDetail>;
  createIssue(input: CreateIssueInput): Promise<IssueDetail>;
  updateIssue(idOrIdentifier: string, input: UpdateIssueInput): Promise<IssueDetail>;
  deleteIssue(idOrIdentifier: string): Promise<void>;
  moveIssue(idOrIdentifier: string, input: MoveIssueInput): Promise<MovedIssue>;
  listChildren(idOrIdentifier: string): Promise<IssueChildren>;
  listComments(issueId: string): Promise<CommentList>;
  createComment(issueId: string, input: CreateCommentInput): Promise<Comment>;
  updateComment(id: string, input: UpdateCommentInput): Promise<Comment>;
  deleteComment(id: string): Promise<void>;
  listActivities(issueId: string): Promise<ActivityList>;
  uploadAttachment(file: File, options?: UploadAttachmentOptions): Promise<Attachment>;
  deleteAttachment(id: string): Promise<void>;
  listIssueAttachments(issueId: string): Promise<IssueAttachmentList>;
  listPins(): Promise<PinList>;
  createPin(input: CreatePinInput): Promise<Pin>;
  deletePin(itemType: PinItemType, itemId: string): Promise<void>;
  reorderPins(ids: readonly string[]): Promise<PinList>;
}

const errorWithDetailsSchema = ErrorResponseSchema.extend({
  error: ErrorResponseSchema.shape.error.extend({
    current: z.unknown().optional(),
    statuses: z.unknown().optional(),
  }),
});

async function errorFromResponse(response: Response): Promise<ApiError> {
  let body: unknown;
  try {
    body = await response.json();
  } catch {
    body = undefined;
  }
  return responseError(response.status, body, response.headers.get("Retry-After"));
}

function responseError(status: number, body: unknown, retryAfterValue: string | null): ApiError {
  const parsed = errorWithDetailsSchema.safeParse(body);
  const retryAfter = retryAfterValue !== null && /^[1-9][0-9]{0,8}$/.test(retryAfterValue)
    ? Number(retryAfterValue)
    : undefined;

  if (!parsed.success) {
    return new ApiError("The server returned an unexpected error response", {
      status,
      code: "unknown",
      retryAfter,
    });
  }
  return new ApiError(parsed.data.error.message, {
    status,
    code: parsed.data.error.code,
    field: parsed.data.error.field,
    details: parseErrorDetails(parsed.data.error.code, parsed.data.error),
    retryAfter,
  });
}

type RequestPath = string | (() => string);
type RequestInput = { method?: string; body?: unknown };

const statusPath = (key: string) => `/api/statuses/${encodeURIComponent(key)}`;
const workflowPath = (id: string) => `/api/workflows/${encodeURIComponent(id)}`;
const projectPath = (id: string) => `/api/projects/${encodeURIComponent(id)}`;
const resourcesPath = (id: string) => `${projectPath(id)}/resources`;
const issuePath = (id: string) => `/api/issues/${encodeURIComponent(id)}`;

const commentPath = (id: string) => `/api/comments/${encodeURIComponent(id)}`;
const attachmentsPath = "/api/attachments";
const pinsPath = "/api/pins";
const truncated = (headers: Headers) => headers.get("X-Baton-Truncated") === "true";

export function createApiClient(options: ApiClientOptions): ApiClient {
  const fetchImpl = options.fetch ?? globalThis.fetch;
  const baseUrl = options.baseUrl.replace(/\/+$/, "");

  function requestHeaders(method: string) {
    const headers = new Headers();
    const workspaceId = options.getWorkspaceId?.();
    if (workspaceId) headers.set("X-Workspace-ID", workspaceId);
    const csrfToken = method === "GET" ? null : options.getCsrfToken?.();
    if (csrfToken) headers.set("X-CSRF-Token", csrfToken);
    return headers;
  }

  function request(path: RequestPath, init: RequestInput): Promise<void>;
  function request<T>(path: RequestPath, init: RequestInput, parse: (data: unknown, headers: Headers) => T): Promise<T>;
  async function request<T>(
    path: RequestPath,
    init: RequestInput,
    parse?: (data: unknown, headers: Headers) => T,
  ): Promise<T | void> {
    let url: string;
    let fetchOptions: RequestInit;
    try {
      const method = init.method ?? "GET";
      const headers = requestHeaders(method);
      if (init.body !== undefined) headers.set("Content-Type", "application/json");
      url = `${baseUrl}${typeof path === "string" ? path : path()}`;
      fetchOptions = {
        method,
        credentials: "include",
        redirect: "error",
        headers,
        body: init.body === undefined ? undefined : JSON.stringify(init.body),
      };
    } catch (cause) {
      throw new ApiError("The API request could not be prepared", {
        status: 0,
        code: "request_failed",
        cause,
      });
    }
    let response: Response;
    try {
      response = await fetchImpl(url, fetchOptions);
    } catch (cause) {
      throw new ApiError("The API request could not reach the server", {
        status: 0,
        code: "network",
        cause,
      });
    }
    if (!response.ok) {
      throw await errorFromResponse(response);
    }
    if (parse) {
      try {
        return parse(await response.json(), response.headers);
      } catch (cause) {
        throw new ApiError("The server returned an invalid success response", {
          status: response.status,
          code: "invalid_response",
          cause,
        });
      }
    }
  }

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
    getMe() {
      return request("/api/me", {}, (data) => MeSchema.parse(data));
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
    listTokens() {
      return request(
        "/api/tokens",
        {},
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
    listMembers() {
      // The server endpoint lands in a later task.
      return request("/api/members", {}, (data) => MemberListSchema.parse(data));
    },
    listStatuses() {
      return request("/api/statuses", {}, (data) => StatusListSchema.parse(data));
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
    listWorkflows() {
      return request("/api/workflows", {}, (data) => WorkflowListSchema.parse(data));
    },
    getWorkflow(id) {
      return request(() => workflowPath(id), {}, (data) => WorkflowSchema.parse(data));
    },
    createWorkflow(input) {
      return request("/api/workflows", { method: "POST", body: workflowBody(input) }, (data) => WorkflowSchema.parse(data));
    },
    updateWorkflow(id, input) {
      // Server support for remapping arrives in a later task.
      return request(() => workflowPath(id), {
        method: "PUT", body: { ...workflowBody(input), remap: input.remap },
      }, (data) => WorkflowSchema.parse(data));
    },
    deleteWorkflow(id) {
      return request(() => workflowPath(id), { method: "DELETE" });
    },
    listProjects() {
      return request("/api/projects", {}, (data) => ProjectListSchema.parse(data));
    },
    getProject(id) {
      return request(() => projectPath(id), {}, (data) => ProjectSchema.parse(data));
    },
    createProject(input) {
      return request("/api/projects", { method: "POST", body: projectBody(input) }, (data) => ProjectSchema.parse(data));
    },
    updateProject(id, input) {
      return request(() => projectPath(id), { method: "PATCH", body: projectBody(input) }, (data) => ProjectSchema.parse(data));
    },
    deleteProject(id) {
      return request(() => projectPath(id), { method: "DELETE" });
    },
    previewProjectWorkflow(id, workflowId) {
      // The server endpoint arrives in a later task.
      return request(() => `${projectPath(id)}/workflow-preview?workflow_id=${encodeURIComponent(workflowId ?? "")}`,
        {}, (data) => ProjectWorkflowPreviewSchema.parse(data));
    },
    updateProjectWorkflow(id, { workflowId, remap }) {
      // The server endpoint arrives in a later task.
      return request(() => `${projectPath(id)}/workflow`, {
        method: "PUT", body: { workflow_id: workflowId, remap },
      }, (data) => ProjectSchema.parse(data));
    },
    listProjectResources(projectId) {
      return request(() => resourcesPath(projectId), {}, (data) => ProjectResourceListSchema.parse(data));
    },
    addProjectResource(projectId, input) {
      return request(() => resourcesPath(projectId), {
        method: "POST", body: addProjectResourceBody(input),
      }, (data) => ProjectResourceSchema.parse(data));
    },
    updateProjectResource(projectId, resourceId, { ref, label, position }) {
      return request(() => `${resourcesPath(projectId)}/${encodeURIComponent(resourceId)}`, {
        method: "PATCH", body: { ref: ref && { git_ref: ref.gitRef, mode: ref.mode }, label, position },
      }, (data) => ProjectResourceSchema.parse(data));
    },
    removeProjectResource(projectId, resourceId) {
      return request(() => `${resourcesPath(projectId)}/${encodeURIComponent(resourceId)}`, { method: "DELETE" });
    },
    listIssues(input = {}) {
      return request(() => issueListPath(input), {}, (data) => IssueListSchema.parse(data));
    },
    getIssue(id) {
      return request(() => issuePath(id), {}, (data) => IssueDetailSchema.parse(data));
    },
    createIssue(input) {
      return request("/api/issues", { method: "POST", body: issueBody(input) }, (data) => IssueDetailSchema.parse(data));
    },
    updateIssue(id, input) {
      return request(() => issuePath(id), { method: "PATCH", body: {
        ...issueBody(input), description_attachment_ids: input.descriptionAttachmentIds,
        revision: input.title !== undefined || input.description !== undefined || input.descriptionAttachmentIds !== undefined
          ? input.revision : undefined,
      } }, (data) => IssueDetailSchema.parse(data));
    },
    deleteIssue(id) {
      return request(() => issuePath(id), { method: "DELETE" });
    },
    moveIssue(id, { statusKey, beforeId, afterId }) {
      return request(() => `${issuePath(id)}/move`, {
        method: "POST", body: { status_key: statusKey, before_id: beforeId, after_id: afterId },
      }, (data) => MovedIssueSchema.parse(data));
    },
    listChildren(id) {
      return request(() => `${issuePath(id)}/children`, {}, (data, headers) => ({
        ...IssueChildrenSchema.parse(data),
        truncated: truncated(headers),
      }));
    },
    listComments(issueId) {
      return request(() => `${issuePath(issueId)}/comments`, {}, (data, headers) => ({
        ...CommentListSchema.parse(data), truncated: truncated(headers),
      }));
    },
    createComment(issueId, { body, replyToId, attachmentIds }) {
      return request(() => `${issuePath(issueId)}/comments`, {
        method: "POST", body: { body, reply_to_id: replyToId, attachment_ids: attachmentIds },
      }, (data) => CommentSchema.parse(data));
    },
    updateComment(id, { body, revision }) {
      return request(() => commentPath(id), { method: "PATCH", body: { body, revision } }, (data) => CommentSchema.parse(data));
    },
    deleteComment(id) {
      return request(() => commentPath(id), { method: "DELETE" });
    },
    listActivities(issueId) {
      return request(() => `${issuePath(issueId)}/activities`, {}, (data, headers) => ({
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
    listIssueAttachments(issueId) {
      return request(() => `${issuePath(issueId)}/attachments`, {}, (data) => IssueAttachmentListSchema.parse(data));
    },
    listPins() {
      return request(pinsPath, {}, (data) => PinListSchema.parse(data));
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
  };
}

const updateNameResponseSchema = MeSchema.pick({ user: true });
