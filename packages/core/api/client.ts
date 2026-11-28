import { MemberListSchema, type MemberList } from "../members/schema";
import { z } from "zod";
import { IssueDependenciesSchema, type IssueDependencies } from "../issues/dependencies-schema";
import { PendingReviewsSchema, ReviewListSchema, type IssueReviews, type PendingReviews, type ReviewDecisionInput } from "../issues/reviews";
import { ActivityListSchema, type ActivityList } from "../activities/schema";
import { IssueAttachmentListSchema, type Attachment, type IssueAttachmentList } from "../attachments/schema";
import { upload, type UploadAttachmentOptions, type UploadRequest } from "../attachments/upload";
import {
  CommentSchema, CommentListSchema, CreateCommentResponseSchema,
  type Comment, type CommentList, type CreateCommentInput, type CreateCommentResponse, type UpdateCommentInput,
} from "../comments/schema";
import { PinSchema, PinListSchema, type Pin, type PinList, type CreatePinInput, type PinItemType } from "../pins/schema";
import {
  AgentWorkloadListSchema, type AgentWorkloadList,
  AgentSchema, AgentListSchema, GenerateAgentDraftSchema, agentBody,
  type Agent, type AgentList, type CreateAgentInput, type GenerateAgentDraft, type GenerateAgentDraftInput,
  type ListAgentsInput, type UpdateAgentInput,
} from "../agents/schema";
import {
  SquadEnvelopeSchema, SquadListSchema, SquadArchiveResultSchema, squadBody,
  type Squad, type SquadList, type SquadArchiveResult, type ListSquadsInput, type CreateSquadInput, type UpdateSquadInput,
} from "../squads/schema";
import {
  ChatEnvelopeSchema, ChatDetailSchema, ChatListPageSchema, SendChatMessageResponseSchema, StopChatRunResponseSchema,
  type Chat, type ChatDetail, type ChatListPage, type SendChatMessageResponse, type StopChatRunResponse,
  type ListChatsInput, type CreateChatInput, type GetChatInput, type UpdateChatInput, type SendChatMessageInput,
} from "../chats/schema";
import {
  MCPServerSchema, MCPServerListSchema, AgentMCPBindingSchema, AgentMCPListSchema,
  AgentPrivateMCPServerSchema, AgentPrivateMCPListSchema, CreateMCPServerSchema, mcpBody,
  type MCPServer, type MCPServerList, type AgentMCPBinding, type AgentMCPList,
  type AgentPrivateMCPServer, type AgentPrivateMCPList, type UpdateMCPServerInput,
  type CreateMCPServerInput, type CreateAgentPrivateMCPInput, type UpdateAgentPrivateMCPInput,
} from "../mcp/schema";
import {
  RuntimeListSchema, BrowseDirsResponseSchema, LocalSkillScanSchema, RuntimeModelListSchema, DeleteRuntimeResultSchema,
  RuntimeProviderListSchema,
  type DeleteRuntimeResult, type RuntimeList, type BrowseDirsResponse, type LocalSkillScan, type RuntimeModelList, type ListRuntimeModelsInput,
  type RuntimeProviderList, type ListRuntimeProvidersInput,
} from "../runtimes/schema";
import {
  SkillListSchema, SkillDetailSchema, SkillFileSchema, SkillImportResultSchema, AgentSkillListSchema,
  AgentSkillBindingSchema, CreateSkillFieldsSchema, skillFileBody, skillUploadBody,
  type SkillList, type SkillDetail, type SkillFile, type SkillImportResult, type AgentSkillList, type AgentSkillBinding,
  type CreateSkillInput, type UpdateSkillInput, type UpsertSkillFileInput,
  type ImportSkillUploadInput, type ImportSkillGitHubInput, type ImportSkillRuntimeInput,
} from "../skills/schema";
import {
  RunSchema, RunListSchema, RunEventPageSchema, RunUsageListSchema, RunInputListSchema, FallbackRunInputResultSchema,
  type Run, type RunList, type RunEventPage, type RunUsageList, type RunInputList, type FallbackRunInputResult,
  type RunListFilters, type IssueRunListFilters, type ListRunEventsInput,
} from "../runs/schema";
import {
  IssueUsageSchema, type IssueUsage,
  UsageBudgetSchema, UsageSummarySchema,
  type UsageBudget, type UsageBudgetUpdateInput, type UsageSummary, type UsageSummaryInput,
} from "../usage/schema";
import { ApiError, parseErrorDetails } from "./errors";
import {
  StatusSchema, StatusListSchema, type Status, type CreateStatusInput, type UpdateStatusInput, type ReorderStatusesInput,
} from "../statuses/schema";
import {
  LabelSchema, LabelListSchema, labelBody, type CreateLabelInput, type Label, type LabelList, type UpdateLabelInput,
} from "../labels/schema";
import {
  SavedIssueViewSchema, SavedIssueViewListSchema, savedIssueViewBody, type CreateSavedIssueViewInput, type SavedIssueView,
  type SavedIssueViewList, type UpdateSavedIssueViewInput,
} from "../issue-views/schema";
import {
  WorkflowSchema, WorkflowListSchema, workflowBody, type Workflow, type CreateWorkflowInput, type UpdateWorkflowInput,
} from "../workflows/schema";
import {
  ProjectSchema, ProjectListSchema, ProjectWorkflowPreviewSchema, projectBody, type Project, type ProjectList, type ProjectWorkflowPreview,
  type CreateProjectInput, type UpdateProjectInput, type UpdateProjectWorkflowInput,
} from "../projects/schema";
import {
  ProjectResourceSchema, ProjectResourceListSchema, addProjectResourceBody,
  type ProjectResource, type ProjectResourceList, type AddProjectResourceInput, type UpdateProjectResourceInput,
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

export interface UpdateWorkspaceInput {
  name: string;
}

export interface CreateTokenInput {
  name: string;
  expiresInDays: 30 | 90 | 365 | null;
}

export interface ApiClient {
  getWorkspaceId(): string | null;
  sendCode(email: string): Promise<SendCodeResult>;
  verifyCode(email: string, code: string): Promise<VerifyCodeResult>;
  logout(): Promise<void>;
  getMe(): Promise<Me>;
  updateName(name: string): Promise<{ user: User }>;
  createWorkspace(input: CreateWorkspaceInput): Promise<Workspace>;
  updateWorkspace(input: UpdateWorkspaceInput): Promise<Workspace>;
  listTokens(): Promise<{ tokens: AccessToken[] }>;
  createToken(input: CreateTokenInput): Promise<CreatedAccessToken>;
  revokeToken(id: string): Promise<void>;
  listMembers(): Promise<MemberList>;
  listStatuses(): Promise<{ statuses: Status[] }>;
  createStatus(input: CreateStatusInput): Promise<Status>;
  updateStatus(key: string, input: UpdateStatusInput): Promise<Status>;
  reorderStatuses(input: ReorderStatusesInput): Promise<void>;
  archiveStatus(key: string): Promise<void>;
  listLabels(): Promise<LabelList>;
  createLabel(input: CreateLabelInput): Promise<Label>;
  updateLabel(id: string, input: UpdateLabelInput): Promise<Label>;
  deleteLabel(id: string): Promise<void>;
  listWorkflows(): Promise<{ workflows: Workflow[] }>;
  getWorkflow(id: string): Promise<Workflow>;
  createWorkflow(input: CreateWorkflowInput): Promise<Workflow>;
  updateWorkflow(id: string, input: UpdateWorkflowInput): Promise<Workflow>;
  deleteWorkflow(id: string): Promise<void>;
  listProjects(): Promise<ProjectList>;
  getProject(id: string): Promise<Project>;
  createProject(input: CreateProjectInput): Promise<Project>;
  updateProject(id: string, input: UpdateProjectInput): Promise<Project>;
  deleteProject(id: string): Promise<void>;
  previewProjectWorkflow(id: string, workflowId: string | null): Promise<ProjectWorkflowPreview>;
  updateProjectWorkflow(id: string, input: UpdateProjectWorkflowInput): Promise<Project>;
  listProjectResources(projectId: string): Promise<ProjectResourceList>;
  addProjectResource(projectId: string, input: AddProjectResourceInput): Promise<ProjectResource>;
  updateProjectResource(projectId: string, resourceId: string, input: UpdateProjectResourceInput): Promise<ProjectResource>;
  removeProjectResource(projectId: string, resourceId: string): Promise<void>;
  listRuntimes(): Promise<RuntimeList>;
  listRuns(filters?: RunListFilters, scope?: RunReadOptions): Promise<RunList>;
  listIssueRuns(issueRef: string, filters?: IssueRunListFilters, scope?: RunReadOptions): Promise<RunList>;
  getRun(id: string, scope?: RunReadOptions): Promise<Run>;
  cancelRun(id: string, scope?: Pick<RunReadOptions, "workspaceId">): Promise<Run>;
  listRunEvents(id: string, input?: ListRunEventsInput, scope?: RunReadOptions): Promise<RunEventPage>;
  listRunInputs(id: string, scope?: RunReadOptions): Promise<RunInputList>;
  fallbackRunInput(runId: string, inputId: string, scope?: Pick<RunReadOptions, "workspaceId">): Promise<FallbackRunInputResult>;
  getRunUsage(id: string, scope?: RunReadOptions): Promise<RunUsageList>;
  browseRuntimeDirs(runtimeId: string, path?: string): Promise<BrowseDirsResponse>;
  listRuntimeLocalSkills(runtimeId: string): Promise<LocalSkillScan>;
  listRuntimeModels(runtimeId: string, input?: ListRuntimeModelsInput, scope?: RunReadOptions): Promise<RuntimeModelList>;
  listRuntimeProviders(runtimeId: string, input?: ListRuntimeProvidersInput, scope?: RunReadOptions): Promise<RuntimeProviderList>;
  deleteRuntime(runtimeId: string, scope?: Pick<RunReadOptions, "workspaceId">): Promise<DeleteRuntimeResult>;
  getUsageSummary(input: UsageSummaryInput, scope?: RunReadOptions): Promise<UsageSummary>;
  getUsageBudget(scope?: RunReadOptions): Promise<UsageBudget>;
  updateUsageBudget(input: UsageBudgetUpdateInput, scope?: Pick<RunReadOptions, "workspaceId">): Promise<UsageBudget>;
  getAgentWorkload(scope?: RunReadOptions): Promise<AgentWorkloadList>;
  getIssueUsage(issueRef: string, scope?: RunReadOptions): Promise<IssueUsage>;
  listAgents(input?: ListAgentsInput): Promise<AgentList>;
  getAgent(id: string): Promise<Agent>;
  createAgent(input: CreateAgentInput): Promise<Agent>;
  updateAgent(id: string, input: UpdateAgentInput): Promise<Agent>;
  archiveAgent(id: string): Promise<Agent>;
  restoreAgent(id: string): Promise<Agent>;
  generateAgentDraft(input: GenerateAgentDraftInput): Promise<GenerateAgentDraft>;
  listSquads(input?: ListSquadsInput, scope?: RunReadOptions): Promise<SquadList>;
  getSquad(id: string, scope?: RunReadOptions): Promise<Squad>;
  createSquad(input: CreateSquadInput): Promise<Squad>;
  updateSquad(id: string, input: UpdateSquadInput): Promise<Squad>;
  archiveSquad(id: string): Promise<SquadArchiveResult>;
  listChats(input?: ListChatsInput, scope?: RunReadOptions): Promise<ChatListPage>;
  createChat(input: CreateChatInput): Promise<Chat>;
  getChat(id: string, input?: GetChatInput, scope?: RunReadOptions): Promise<ChatDetail>;
  updateChat(id: string, input: UpdateChatInput): Promise<Chat>;
  sendChatMessage(id: string, input: SendChatMessageInput): Promise<SendChatMessageResponse>;
  listChatRunEvents(chatId: string, runId: string, input?: ListRunEventsInput, scope?: RunReadOptions): Promise<RunEventPage>;
  stopChatRun(chatId: string, runId: string): Promise<StopChatRunResponse>;
  ackChatDraftRecovery(chatId: string, runId: string): Promise<void>;
  archiveChat(id: string): Promise<Chat>;
  restoreChat(id: string): Promise<Chat>;
  deleteChat(id: string): Promise<void>;
  listSkills(): Promise<SkillList>;
  getSkill(id: string): Promise<SkillDetail>;
  createSkill(input: CreateSkillInput): Promise<SkillDetail>;
  updateSkill(id: string, input: UpdateSkillInput): Promise<SkillDetail>;
  deleteSkill(id: string): Promise<void>;
  upsertSkillFile(id: string, input: UpsertSkillFileInput): Promise<SkillFile>;
  deleteSkillFile(id: string, path: string): Promise<void>;
  importSkillUpload(input: ImportSkillUploadInput): Promise<SkillImportResult>;
  importSkillGitHub(input: ImportSkillGitHubInput): Promise<SkillImportResult>;
  importSkillRuntime(input: ImportSkillRuntimeInput): Promise<SkillImportResult>;
  refreshSkill(id: string): Promise<SkillDetail>;
  listAgentSkills(agentId: string): Promise<AgentSkillList>;
  bindAgentSkill(agentId: string, skillId: string, enabled: boolean): Promise<AgentSkillBinding>;
  unbindAgentSkill(agentId: string, skillId: string): Promise<void>;
  listMCPServers(): Promise<MCPServerList>;
  createMCPServer(input: CreateMCPServerInput): Promise<MCPServer>;
  updateMCPServer(id: string, input: UpdateMCPServerInput): Promise<MCPServer>;
  deleteMCPServer(id: string): Promise<void>;
  listAgentMCPServers(agentId: string): Promise<AgentMCPList>;
  bindAgentMCP(agentId: string, mcpServerId: string, enabled: boolean): Promise<AgentMCPBinding>;
  unbindAgentMCP(agentId: string, mcpServerId: string): Promise<void>;
  listAgentPrivateMCPServers(agentId: string): Promise<AgentPrivateMCPList>;
  createAgentPrivateMCP(agentId: string, input: CreateAgentPrivateMCPInput): Promise<AgentPrivateMCPServer>;
  updateAgentPrivateMCP(agentId: string, id: string, input: UpdateAgentPrivateMCPInput): Promise<AgentPrivateMCPServer>;
  deleteAgentPrivateMCP(agentId: string, id: string): Promise<void>;
  listIssues(input?: ListIssuesInput): Promise<IssueList>;
  getIssue(idOrIdentifier: string): Promise<IssueDetail>;
  listIssueDependencies(idOrIdentifier: string): Promise<IssueDependencies>;
  addIssueDependency(idOrIdentifier: string, blocker: string): Promise<void>;
  removeIssueDependency(idOrIdentifier: string, blockerId: string): Promise<void>;
  createIssue(input: CreateIssueInput, scope?: Pick<RunReadOptions, "workspaceId">): Promise<IssueDetail>;
  publishChatIssue(chatId: string, messageId: string, input: CreateIssueInput, replaceDeletedIssueId?: string): Promise<IssueDetail>;
  getChatIssueReceipt(chatId: string, messageId: string): Promise<{ issueId: string | null; deletedIssueId?: string }>;
  listIssueReviews(issueId: string): Promise<IssueReviews>;
  listMyReviews(): Promise<PendingReviews>;
  decideIssueReview(issueId: string, id: string, input: ReviewDecisionInput): Promise<IssueDetail>;
  reassignIssueReview(issueId: string, id: string, reviewerId: string): Promise<void>;
  updateIssue(idOrIdentifier: string, input: UpdateIssueInput): Promise<IssueDetail>;
  deleteIssue(idOrIdentifier: string): Promise<void>;
  moveIssue(idOrIdentifier: string, input: MoveIssueInput): Promise<MovedIssue>;
  listChildren(idOrIdentifier: string): Promise<IssueChildren>;
  listComments(issueId: string): Promise<CommentList>;
  createComment(issueId: string, input: CreateCommentInput): Promise<CreateCommentResponse>;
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
  /** Lists the saved views of the issues page, or of one project page when `projectId` is given. */
  listIssueViews(projectId?: string): Promise<SavedIssueViewList>;
  getIssueView(id: string): Promise<SavedIssueView>;
  createIssueView(input: CreateSavedIssueViewInput): Promise<SavedIssueView>;
  updateIssueView(id: string, input: UpdateSavedIssueViewInput): Promise<SavedIssueView>;
  deleteIssueView(id: string): Promise<void>;
}

const errorWithDetailsSchema = ErrorResponseSchema.extend({
  error: ErrorResponseSchema.shape.error.extend({
    current: z.unknown().optional(),
    statuses: z.unknown().optional(),
    existing_id: z.unknown().optional(),
    details: z.unknown().optional(),
  }),
});

async function errorFromResponse(response: Response, signal?: AbortSignal): Promise<ApiError> {
  let body: unknown;
  try {
    body = await response.json();
  } catch (cause) {
    preserveAbort(signal, cause);
    body = undefined;
  }
  return responseError(response.status, body, response.headers.get("Retry-After"));
}

function preserveAbort(signal: AbortSignal | undefined, cause: unknown) {
  if (cause instanceof DOMException && cause.name === "AbortError") throw cause;
  signal?.throwIfAborted();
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
type RunReadOptions = { workspaceId?: string | null; signal?: AbortSignal };
type RequestInput = RunReadOptions & { method?: string } & (
  | { body?: unknown; multipart?: never }
  | { body?: never; multipart: () => FormData }
);

const statusPath = (key: string) => `/api/statuses/${encodeURIComponent(key)}`;
const labelPath = (id: string) => `/api/labels/${encodeURIComponent(id)}`;
const issueViewPath = (id: string) => `/api/issue-views/${encodeURIComponent(id)}`;
const workflowPath = (id: string) => `/api/workflows/${encodeURIComponent(id)}`;
const projectPath = (id: string) => `/api/projects/${encodeURIComponent(id)}`;
const resourcesPath = (id: string) => `${projectPath(id)}/resources`;
const issuePath = (id: string) => `/api/issues/${encodeURIComponent(id)}`;

const commentPath = (id: string) => `/api/comments/${encodeURIComponent(id)}`;
const attachmentsPath = "/api/attachments";
const pinsPath = "/api/pins";
const runsPath = "/api/runs";
const runPath = (id: string) => `${runsPath}/${encodeURIComponent(id)}`;
const runtimesPath = "/api/runtimes";
const agentsPath = "/api/agents";
const squadsPath = "/api/squads";
const chatsPath = "/api/chats";
const skillsPath = "/api/skills";
const mcpServersPath = "/api/mcp-servers";
const runtimePath = (id: string) => `${runtimesPath}/${encodeURIComponent(id)}`;
const agentPath = (id: string) => `${agentsPath}/${encodeURIComponent(id)}`;
const squadPath = (id: string) => `${squadsPath}/${encodeURIComponent(id)}`;
const chatPath = (id: string) => `${chatsPath}/${encodeURIComponent(id)}`;
const chatIssuePath = (chatId: string, messageId: string) => `${chatPath(chatId)}/messages/${encodeURIComponent(messageId)}/issue`;
const skillPath = (id: string) => `${skillsPath}/${encodeURIComponent(id)}`;
const mcpServerPath = (id: string) => `${mcpServersPath}/${encodeURIComponent(id)}`;
const agentSkillsPath = (id: string) => `${agentPath(id)}/skills`;
const agentMCPPath = (id: string) => `${agentPath(id)}/mcp-servers`;
const agentPrivateMCPPath = (id: string) => `${agentPath(id)}/private-mcp-servers`;
const truncated = (headers: Headers) => headers.get("X-Baton-Truncated") === "true";

function withQuery(path: string, params: Record<string, string | number | boolean | undefined>) {
  const query = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    if (value !== undefined) query.set(key, String(value));
  }
  return query.size ? `${path}?${query}` : path;
}

function parseCreateInput<T>(schema: z.ZodType<T>, input: unknown): T {
  const parsed = schema.safeParse(input);
  if (parsed.success) return parsed.data;
  const issue = parsed.error.issues[0];
  throw new ApiError("Invalid create input", {
    status: 400,
    code: "validation",
    field: issue?.path[0]?.toString(),
  });
}

export function createApiClient(options: ApiClientOptions): ApiClient {
  const fetchImpl = options.fetch ?? globalThis.fetch;
  const baseUrl = options.baseUrl.replace(/\/+$/, "");

  const getWorkspaceId = () => options.getWorkspaceId?.() ?? null;

  function requestHeaders(method: string, workspaceId = getWorkspaceId()) {
    const headers = new Headers();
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
      const headers = requestHeaders(method, init.workspaceId);
      if (init.body !== undefined) headers.set("Content-Type", "application/json");
      url = `${baseUrl}${typeof path === "string" ? path : path()}`;
      fetchOptions = {
        method,
        credentials: "include",
        redirect: "error",
        headers,
        signal: init.signal,
        body: init.multipart?.() ?? JSON.stringify(init.body),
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
      init.signal?.throwIfAborted();
      throw new ApiError("The API request could not reach the server", {
        status: 0,
        code: "network",
        cause,
      });
    }
    if (!response.ok) {
      throw await errorFromResponse(response, init.signal);
    }
    if (parse) {
      try {
        return parse(await response.json(), response.headers);
      } catch (cause) {
        preserveAbort(init.signal, cause);
        throw new ApiError("The server returned an invalid success response", {
          status: response.status,
          code: "invalid_response",
          cause,
        });
      }
    }
  }

  return {
    getWorkspaceId,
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
    updateWorkspace({ name }) {
      return request("/api/workspace", { method: "PATCH", body: { name } }, (data) => WorkspaceSchema.parse(data));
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
      return request("/api/members", {}, (data, headers) => ({ ...MemberListSchema.parse(data), truncated: truncated(headers) }));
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
    listLabels() {
      return request("/api/labels", {}, (data) => LabelListSchema.parse(data));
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
      return request(() => workflowPath(id), {
        method: "PUT", body: { ...workflowBody(input), remap: input.remap },
      }, (data) => WorkflowSchema.parse(data));
    },
    deleteWorkflow(id) {
      return request(() => workflowPath(id), { method: "DELETE" });
    },
    listProjects() {
      return request("/api/projects", {}, (data, headers) => ({ ...ProjectListSchema.parse(data), truncated: truncated(headers) }));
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
      return request(() => `${projectPath(id)}/workflow-preview?workflow_id=${encodeURIComponent(workflowId ?? "")}`,
        {}, (data) => ProjectWorkflowPreviewSchema.parse(data));
    },
    updateProjectWorkflow(id, { workflowId, remap }) {
      return request(() => `${projectPath(id)}/workflow`, {
        method: "PUT", body: { workflow_id: workflowId, remap },
      }, (data) => ProjectSchema.parse(data));
    },
    listProjectResources(projectId) {
      return request(() => resourcesPath(projectId), {}, (data, headers) => ({ ...ProjectResourceListSchema.parse(data), truncated: truncated(headers) }));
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
    listRuntimes() {
      return request(runtimesPath, {}, data => RuntimeListSchema.parse(data));
    },
    listRuns({ issueId, agentId, status, cursor, limit } = {}, scope = {}) {
      return request(() => withQuery(runsPath, { issue_id: issueId, agent_id: agentId, status, cursor, limit }),
        scope, data => RunListSchema.parse(data));
    },
    listIssueRuns(issueRef, { agentId, status, cursor, limit } = {}, scope = {}) {
      return request(() => withQuery(`${issuePath(issueRef)}/runs`, { agent_id: agentId, status, cursor, limit }),
        scope, data => RunListSchema.parse(data));
    },
    getRun(id, scope = {}) {
      return request(() => runPath(id), scope, data => RunSchema.parse(data));
    },
    cancelRun(id, scope = {}) {
      return request(() => `${runPath(id)}/cancel`, { ...scope, method: "POST" }, data => RunSchema.parse(data));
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
    browseRuntimeDirs(runtimeId, path) {
      return request(() => `${runtimePath(runtimeId)}/browse-dirs`, { method: "POST", body: { path } },
        data => BrowseDirsResponseSchema.parse(data));
    },
    listRuntimeLocalSkills(runtimeId) {
      return request(() => `${runtimePath(runtimeId)}/local-skills`, {}, data => LocalSkillScanSchema.parse(data));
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
    getAgentWorkload(scope = {}) {
      return request(`${agentsPath}/workload`, scope, data => AgentWorkloadListSchema.parse(data));
    },
    getIssueUsage(issueRef, scope = {}) {
      return request(() => `${issuePath(issueRef)}/usage`, scope, data => IssueUsageSchema.parse(data));
    },
    listAgents({ includeArchived } = {}) {
      return request(includeArchived === undefined ? agentsPath : `${agentsPath}?include_archived=${includeArchived}`, {},
        data => AgentListSchema.parse(data));
    },
    getAgent(id) {
      return request(() => agentPath(id), {}, data => AgentSchema.parse(data));
    },
    createAgent(input) {
      return request(agentsPath, { method: "POST", body: agentBody(input) }, data => AgentSchema.parse(data));
    },
    updateAgent(id, input) {
      return request(() => agentPath(id), { method: "PATCH", body: agentBody(input) }, data => AgentSchema.parse(data));
    },
    archiveAgent(id) {
      return request(() => `${agentPath(id)}/archive`, { method: "POST" }, data => AgentSchema.parse(data));
    },
    restoreAgent(id) {
      return request(() => `${agentPath(id)}/restore`, { method: "POST" }, data => AgentSchema.parse(data));
    },
    generateAgentDraft({ runtimeId, prompt, currentDraft }) {
      const current_draft = currentDraft && {
        name: currentDraft.name, description: currentDraft.description, instructions: currentDraft.instructions,
        suggested_skill_ids: currentDraft.suggestedSkillIds,
      };
      return request(`${agentsPath}/generate`, { method: "POST", body: { runtime_id: runtimeId, prompt, current_draft } },
        data => GenerateAgentDraftSchema.parse(data));
    },
    listSquads({ includeArchived } = {}, scope = {}) {
      return request(() => withQuery(squadsPath, { include_archived: includeArchived }), scope,
        data => SquadListSchema.parse(data));
    },
    getSquad(id, scope = {}) {
      return request(() => squadPath(id), scope, data => SquadEnvelopeSchema.parse(data));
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
    listChats({ includeArchived, limit, cursor } = {}, scope = {}) {
      return request(() => withQuery(chatsPath, { include_archived: includeArchived, limit, cursor }), scope,
        data => ChatListPageSchema.parse(data));
    },
    createChat({ agent_id, title }) {
      return request(chatsPath, { method: "POST", body: { agent_id, title } }, data => ChatEnvelopeSchema.parse(data));
    },
    getChat(id, { limit, beforeTurnSeq } = {}, scope = {}) {
      return request(() => withQuery(chatPath(id), { limit, before_turn_seq: beforeTurnSeq }), scope,
        data => ChatDetailSchema.parse(data));
    },
    updateChat(id, { title }) {
      return request(() => chatPath(id), { method: "PATCH", body: { title } }, data => ChatEnvelopeSchema.parse(data));
    },
    sendChatMessage(id, { body, client_op_id, busy_action, target_run_id }) {
      return request(() => `${chatPath(id)}/messages`, {
        method: "POST",
        body: { body, client_op_id, busy_action, target_run_id },
      }, data => SendChatMessageResponseSchema.parse(data));
    },
    listChatRunEvents(chatId, runId, { afterSeq, limit } = {}, scope = {}) {
      return request(() => withQuery(`${chatPath(chatId)}/runs/${encodeURIComponent(runId)}/events`, {
        after_seq: afterSeq, limit,
      }), scope, data => RunEventPageSchema.parse(data));
    },
    stopChatRun(chatId, runId) {
      return request(() => `${chatPath(chatId)}/runs/${encodeURIComponent(runId)}/stop`, { method: "POST" },
        data => StopChatRunResponseSchema.parse(data));
    },
    ackChatDraftRecovery(chatId, runId) {
      return request(() => `${chatPath(chatId)}/draft-recovery/ack`, { method: "POST", body: { run_id: runId } });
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
    listSkills() {
      return request(skillsPath, {}, data => SkillListSchema.parse(data));
    },
    getSkill(id) {
      return request(() => skillPath(id), {}, data => SkillDetailSchema.parse(data));
    },
    async createSkill(input) {
      const fields = parseCreateInput(CreateSkillFieldsSchema, input);
      return request(skillsPath, { method: "POST", body: { ...fields, files: input.files?.map(skillFileBody) } },
        data => SkillDetailSchema.parse(data));
    },
    updateSkill(id, { name, description, content }) {
      return request(() => skillPath(id), { method: "PATCH", body: { name, description, content } },
        data => SkillDetailSchema.parse(data));
    },
    deleteSkill(id) {
      return request(() => skillPath(id), { method: "DELETE" });
    },
    upsertSkillFile(id, input) {
      return request(() => `${skillPath(id)}/files`, {
        method: "PUT", body: { ...skillFileBody(input), create_only: input.createOnly ? true : undefined },
      }, data => SkillFileSchema.parse(data));
    },
    deleteSkillFile(id, path) {
      return request(() => `${skillPath(id)}/files?path=${encodeURIComponent(path)}`, { method: "DELETE" });
    },
    importSkillUpload(input) {
      return request(`${skillsPath}/import/upload`, { method: "POST", multipart: () => skillUploadBody(input) },
        data => SkillImportResultSchema.parse(data));
    },
    importSkillGitHub({ url, onConflict }) {
      return request(`${skillsPath}/import/github`, { method: "POST", body: { url, on_conflict: onConflict } },
        data => SkillImportResultSchema.parse(data));
    },
    importSkillRuntime({ runtimeId, candidateId, onConflict }) {
      return request(`${skillsPath}/import/runtime`, {
        method: "POST", body: { runtime_id: runtimeId, candidate_id: candidateId, on_conflict: onConflict },
      }, data => SkillImportResultSchema.parse(data));
    },
    refreshSkill(id) {
      return request(() => `${skillPath(id)}/refresh`, { method: "POST" }, data => SkillDetailSchema.parse(data));
    },
    listAgentSkills(agentId) {
      return request(() => agentSkillsPath(agentId), {}, data => AgentSkillListSchema.parse(data));
    },
    bindAgentSkill(agentId, skillId, enabled) {
      return request(() => `${agentSkillsPath(agentId)}/${encodeURIComponent(skillId)}`, { method: "PUT", body: { enabled } },
        data => AgentSkillBindingSchema.parse(data));
    },
    unbindAgentSkill(agentId, skillId) {
      return request(() => `${agentSkillsPath(agentId)}/${encodeURIComponent(skillId)}`, { method: "DELETE" });
    },
    listMCPServers() {
      return request(mcpServersPath, {}, data => MCPServerListSchema.parse(data));
    },
    async createMCPServer(input) {
      const config = parseCreateInput(CreateMCPServerSchema, input);
      return request(mcpServersPath, { method: "POST", body: mcpBody(config) }, data => MCPServerSchema.parse(data));
    },
    updateMCPServer(id, input) {
      return request(() => mcpServerPath(id), { method: "PATCH", body: mcpBody(input) }, data => MCPServerSchema.parse(data));
    },
    deleteMCPServer(id) {
      return request(() => mcpServerPath(id), { method: "DELETE" });
    },
    listAgentMCPServers(agentId) {
      return request(() => agentMCPPath(agentId), {}, data => AgentMCPListSchema.parse(data));
    },
    bindAgentMCP(agentId, mcpServerId, enabled) {
      return request(() => `${agentMCPPath(agentId)}/${encodeURIComponent(mcpServerId)}`, { method: "PUT", body: { enabled } },
        data => AgentMCPBindingSchema.parse(data));
    },
    unbindAgentMCP(agentId, mcpServerId) {
      return request(() => `${agentMCPPath(agentId)}/${encodeURIComponent(mcpServerId)}`, { method: "DELETE" });
    },
    listAgentPrivateMCPServers(agentId) {
      return request(() => agentPrivateMCPPath(agentId), {}, data => AgentPrivateMCPListSchema.parse(data));
    },
    async createAgentPrivateMCP(agentId, input) {
      const config = parseCreateInput(CreateMCPServerSchema, input);
      return request(() => agentPrivateMCPPath(agentId), {
        method: "POST", body: { ...mcpBody(config), enabled: input.enabled },
      }, data => AgentPrivateMCPServerSchema.parse(data));
    },
    updateAgentPrivateMCP(agentId, id, input) {
      return request(() => `${agentPrivateMCPPath(agentId)}/${encodeURIComponent(id)}`, {
        method: "PATCH", body: { ...mcpBody(input), enabled: input.enabled },
      }, data => AgentPrivateMCPServerSchema.parse(data));
    },
    deleteAgentPrivateMCP(agentId, id) {
      return request(() => `${agentPrivateMCPPath(agentId)}/${encodeURIComponent(id)}`, { method: "DELETE" });
    },
    listIssues(input = {}) {
      return request(() => issueListPath(input), {}, (data) => IssueListSchema.parse(data));
    },
    getIssue(id) {
      return request(() => issuePath(id), {}, (data) => IssueDetailSchema.parse(data));
    },
    listIssueDependencies(id) {
      return request(() => `${issuePath(id)}/dependencies`, {}, data => IssueDependenciesSchema.parse(data));
    },
    addIssueDependency(id, blocker) {
      return request(() => `${issuePath(id)}/dependencies`, { method: "POST", body: { blocker } });
    },
    removeIssueDependency(id, blockerId) {
      return request(() => `${issuePath(id)}/dependencies/${encodeURIComponent(blockerId)}`, { method: "DELETE" });
    },
    createIssue(input, scope = {}) {
      return request("/api/issues", { ...scope, method: "POST", body: issueBody(input) }, (data) => IssueDetailSchema.parse(data));
    },
    publishChatIssue(chatId, messageId, input, replaceDeletedIssueId) {
      const query = replaceDeletedIssueId ? "?replace_deleted_issue_id=" + encodeURIComponent(replaceDeletedIssueId) : "";
      return request(() => chatIssuePath(chatId, messageId) + query, { method: "POST", body: issueBody(input) }, data => IssueDetailSchema.parse(data));
    },
    getChatIssueReceipt(chatId, messageId) {
      return request(() => chatIssuePath(chatId, messageId), {}, data => {
        const row = z.object({ issue_id: z.string().nullable(), deleted_issue_id: z.string().optional() }).parse(data);
        return { issueId: row.issue_id, deletedIssueId: row.deleted_issue_id };
      });
    },
    listIssueReviews(id) {
      return request(() => `${issuePath(id)}/reviews`,{},data=>ReviewListSchema.parse(data));
    },
    listMyReviews() {
      return request("/api/reviews/mine",{},data=>PendingReviewsSchema.parse(data));
    },
    decideIssueReview(issueId,id,input) {
      return request(()=>`${issuePath(issueId)}/reviews/${encodeURIComponent(id)}/decision`,{method:"POST",
        body:{state:input.state,reason:input.reason,back_status_key:input.backStatusKey}},data=>IssueDetailSchema.parse(data));
    },
    reassignIssueReview(issueId,id,reviewerId) {
      return request(()=>`${issuePath(issueId)}/reviews/${encodeURIComponent(id)}/reviewer`,{method:"POST",body:{reviewer_id:reviewerId}});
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
    moveIssue(id, { statusKey, beforeId, afterId, reviewSummary, reviewCommentId }) {
      return request(() => `${issuePath(id)}/move`, {
        method: "POST", body: { status_key: statusKey, before_id: beforeId, after_id: afterId, review_summary: reviewSummary, review_comment_id: reviewCommentId },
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
    createComment(issueId, { body, replyToId, attachmentIds, client_op_id, busy_actions }) {
      return request(() => `${issuePath(issueId)}/comments`, {
        method: "POST",
        body: {
          body,
          reply_to_id: replyToId,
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
      return request(() => `${issuePath(issueId)}/attachments`, {}, (data, headers) => ({ ...IssueAttachmentListSchema.parse(data), truncated: truncated(headers) }));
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
    listIssueViews(projectId) {
      return request(() => projectId === undefined ? "/api/issue-views" : `/api/issue-views?project_id=${encodeURIComponent(projectId)}`,
        {}, (data) => SavedIssueViewListSchema.parse(data));
    },
    getIssueView(id) {
      return request(() => issueViewPath(id), {}, (data) => SavedIssueViewSchema.parse(data));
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
  };
}

const updateNameResponseSchema = MeSchema.pick({ user: true });
