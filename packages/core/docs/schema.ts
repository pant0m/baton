import { z } from "zod";
import { timestamp, withUnknown } from "../api/work-fields";
import { RunSchema } from "../runs/schema";

export const DocDiscussionRunsSchema = z.object({
  runs: z.array(z.object({ thread_id: z.string(), run: RunSchema }).transform(({ thread_id, run }) => ({
    threadId: thread_id,
    run,
  }))).nullish().transform(runs => runs ?? []),
});
export type DocDiscussionRuns = z.infer<typeof DocDiscussionRunsSchema>;

export const DocActorTypeSchema = withUnknown(["member", "agent", "squad"]);
export type DocActorType = z.infer<typeof DocActorTypeSchema>;

export type DocVisibility = "workspace" | "private";
export const DocVisibilitySchema = z.unknown().optional().transform(
  (value): DocVisibility => (value === "private" ? "private" : "workspace"),
);

const docSummaryFields = {
  id: z.string(),
  workspace_id: z.string(),
  project_id: z.string().nullish().transform((value) => value ?? null),
  parent_id: z.string().nullish().transform((value) => value ?? null),
  folder_id: z.string().nullish().transform((value) => value ?? null),
  visibility: DocVisibilitySchema,
  title: z.string(),
  icon: z.string().nullish().transform((value) => value ?? ""),
  position: z.number().nullish().transform((value) => value ?? 0),
  revision: z.number().int(),
  created_by_type: DocActorTypeSchema.nullish().transform((value) => value ?? "unknown"),
  created_by_id: z.string().nullish().transform((value) => value ?? ""),
  updated_by_type: DocActorTypeSchema.nullish().transform((value) => value ?? "unknown"),
  updated_by_id: z.string().nullish().transform((value) => value ?? ""),
  archived_at: timestamp.nullish().transform((value) => value ?? null),
  created_at: timestamp,
  updated_at: timestamp,
};

function mapDocSummary<T extends z.infer<z.ZodObject<typeof docSummaryFields>>>({
  workspace_id,
  project_id,
  parent_id,
  folder_id,
  created_by_type,
  created_by_id,
  updated_by_type,
  updated_by_id,
  archived_at,
  created_at,
  updated_at,
  ...rest
}: T) {
  return {
    ...rest,
    workspaceId: workspace_id,
    projectId: project_id,
    parentId: parent_id,
    folderId: folder_id,
    createdByType: created_by_type,
    createdById: created_by_id,
    updatedByType: updated_by_type,
    updatedById: updated_by_id,
    archivedAt: archived_at,
    createdAt: created_at,
    updatedAt: updated_at,
  };
}

export const DocSummarySchema = z.object(docSummaryFields).transform(mapDocSummary);

const blockAuthors = z.array(z.object({ type: DocActorTypeSchema, id: z.string(), updated_at: timestamp, start: z.number().int().optional(), end: z.number().int().optional() })).nullish();

export const DocDetailSchema = z
  .object({
    ...docSummaryFields,
    block_authors: blockAuthors,
    content: z.string().nullish().transform((value) => value ?? ""),
  })
  .transform(({ content, ...summary }) => ({
    ...mapDocSummary(summary),
    content,
  }));

export const DocListSchema = z.object({
  docs: z.array(DocSummarySchema).nullish().transform((items) => items ?? []),
});

export const DocRevisionSchema = z
  .object({
    id: z.string(),
    workspace_id: z.string(),
    doc_id: z.string(),
    source: z.object({ kind: z.enum(["chat", "discussion", "issue"]).catch("chat"), id: z.string().optional(), doc_id: z.string().optional(), thread_id: z.string().optional(), label: z.string().optional() }).nullish(),
    run_id: z.string().nullish(),
    group_revision: z.number().int().optional(),
    contributors: z.array(z.object({ type: DocActorTypeSchema, id: z.string() })).optional(),
    block_authors: blockAuthors,
    revision: z.number().int(),
    title: z.string(),
    content: z.string().nullish().transform((value) => value ?? ""),
    summary: z.string().nullish().transform((value) => value ?? ""),
    author_type: DocActorTypeSchema.nullish().transform((value) => value ?? "unknown"),
    author_id: z.string().nullish().transform((value) => value ?? ""),
    created_at: timestamp,
  })
  .transform(({ workspace_id, doc_id, author_type, author_id, created_at, ...rev }) => ({
    ...rev,
    workspaceId: workspace_id,
    docId: doc_id,
    authorType: author_type,
    authorId: author_id,
    createdAt: created_at,
  }));

export const DocRevisionListSchema = z.object({
  revisions: z.array(DocRevisionSchema).nullish().transform((items) => items ?? []),
});

export const DocCommentSchema = z
  .object({
    id: z.string(),
    workspace_id: z.string(),
    doc_id: z.string(),
    unavailable_agents: z.array(z.string()).optional(),
    reply_notice: z.string().optional(),
    parent_id: z.string().nullish().transform((value) => value ?? null),
    anchor_quote: z.string().nullish().transform((value) => value ?? ""),
    anchor_prefix: z.string().nullish().transform((value) => value ?? ""),
    anchor_suffix: z.string().nullish().transform((value) => value ?? ""),
    body: z.string(),
    author_type: DocActorTypeSchema.nullish().transform((value) => value ?? "unknown"),
    author_id: z.string().nullish().transform((value) => value ?? ""),
    resolved_at: timestamp.nullish().transform((value) => value ?? null),
    resolved_by: z.string().nullish().transform((value) => value ?? null),
    chat_id: z.string().nullish().transform((value) => value ?? null),
    run_id: z.string().nullish().transform((value) => value ?? null),
    created_at: timestamp,
    updated_at: timestamp,
  })
  .transform(({
    workspace_id,
    doc_id,
    parent_id,
    anchor_quote,
    anchor_prefix,
    anchor_suffix,
    author_type,
    author_id,
    resolved_at,
    resolved_by,
    chat_id,
    run_id,
    created_at,
    updated_at,
    ...comment
  }) => ({
    ...comment,
    workspaceId: workspace_id,
    docId: doc_id,
    parentId: parent_id,
    anchorQuote: anchor_quote,
    anchorPrefix: anchor_prefix,
    anchorSuffix: anchor_suffix,
    authorType: author_type,
    authorId: author_id,
    resolvedAt: resolved_at,
    resolvedBy: resolved_by,
    chatId: chat_id,
    runId: run_id,
    createdAt: created_at,
    updatedAt: updated_at,
  }));

export const DocCommentListSchema = z.object({
  comments: z.array(DocCommentSchema).nullish().transform((items) => items ?? []),
});

export const DeleteDocResultSchema = z.object({
  deleted: z.boolean().optional().default(true),
});

const DocDetailEnvelopeSchema = z.object({ doc: DocDetailSchema }).transform(({ doc }) => doc);
const DocCommentEnvelopeSchema = z.object({ comment: DocCommentSchema }).transform(({ comment }) => comment);

export function parseDocDetailResponse(data: unknown): DocDetail {
  const envelope = DocDetailEnvelopeSchema.safeParse(data);
  if (envelope.success) return envelope.data;
  return DocDetailSchema.parse(data);
}

export function parseDocCommentResponse(data: unknown): DocComment {
  const envelope = DocCommentEnvelopeSchema.safeParse(data);
  if (envelope.success) return envelope.data;
  return DocCommentSchema.parse(data);
}

export type DocSummary = z.infer<typeof DocSummarySchema>;
export type DocDetail = z.infer<typeof DocDetailSchema>;
export type DocList = z.infer<typeof DocListSchema>;
export type DocRevision = z.infer<typeof DocRevisionSchema>;
export type DocRevisionList = z.infer<typeof DocRevisionListSchema>;
export type DocComment = z.infer<typeof DocCommentSchema>;
export type DocCommentList = z.infer<typeof DocCommentListSchema>;
export type DeleteDocResult = z.infer<typeof DeleteDocResultSchema>;

export interface ListDocsInput {
  projectId?: string;
  folderId?: string;
  includeArchived?: boolean;
}

export function normalizeDocListFilters(input: ListDocsInput = {}) {
  return {
    projectId: input.projectId ?? null,
    folderId: input.folderId ?? null,
    includeArchived: Boolean(input.includeArchived),
  };
}

export interface CreateDocInput {
  title: string;
  content?: string;
  icon?: string;
  parentId?: string | null;
  folderId?: string | null;
  projectId?: string | null;
}

export function createDocBody(input: CreateDocInput) {
  return {
    title: input.title,
    ...(input.content !== undefined ? { content: input.content } : {}),
    ...(input.icon !== undefined ? { icon: input.icon } : {}),
    ...(input.parentId !== undefined ? { parent_id: input.parentId } : {}),
    ...(input.folderId !== undefined ? { folder_id: input.folderId } : {}),
    ...(input.projectId !== undefined ? { project_id: input.projectId } : {}),
  };
}

export interface CreatePrivateDocInput {
  title: string;
  content?: string;
  icon?: string;
}

export function createPrivateDocBody(input: CreatePrivateDocInput) {
  return {
    title: input.title,
    ...(input.content !== undefined ? { content: input.content } : {}),
    ...(input.icon !== undefined ? { icon: input.icon } : {}),
  };
}

export interface SetDocVisibilityInput {
  visibility: DocVisibility;
  expectedRevision: number;
  projectId?: string | null;
  folderId?: string | null;
}

export function setDocVisibilityBody(input: SetDocVisibilityInput) {
  return {
    visibility: input.visibility,
    expected_revision: input.expectedRevision,
    ...(input.projectId !== undefined ? { project_id: input.projectId } : {}),
    ...(input.folderId !== undefined ? { folder_id: input.folderId } : {}),
  };
}

export interface UpdateDocInput {
  expectedRevision: number;
  title?: string;
  content?: string;
  icon?: string;
  projectId?: string | null;
  summary?: string;
  archived?: boolean;
}

export function updateDocBody(input: UpdateDocInput) {
  return {
    expected_revision: input.expectedRevision,
    ...(input.title !== undefined ? { title: input.title } : {}),
    ...(input.content !== undefined ? { content: input.content } : {}),
    ...(input.icon !== undefined ? { icon: input.icon } : {}),
    ...(input.projectId !== undefined ? { project_id: input.projectId } : {}),
    ...(input.summary !== undefined ? { summary: input.summary } : {}),
    ...(input.archived !== undefined ? { archived: input.archived } : {}),
  };
}

export interface MoveDocInput {
  parentId?: string | null;
  folderId?: string | null;
  position?: number;
}

export function moveDocBody(input: MoveDocInput) {
  return {
    parent_id: input.parentId ?? null,
    ...(input.folderId !== undefined ? { folder_id: input.folderId } : {}),
    ...(input.position !== undefined ? { position: input.position } : {}),
  };
}

export const DocFolderSchema = z
  .object({
    id: z.string(),
    workspace_id: z.string(),
    parent_id: z.string().nullish().transform((value) => value ?? null),
    name: z.string(),
    position: z.number().nullish().transform((value) => value ?? 0),
    created_by_type: DocActorTypeSchema.nullish().transform((value) => value ?? "unknown"),
    created_by_id: z.string().nullish().transform((value) => value ?? ""),
    created_at: timestamp,
    updated_at: timestamp,
  })
  .transform(({ workspace_id, parent_id, created_by_type, created_by_id, created_at, updated_at, ...rest }) => ({
    ...rest,
    workspaceId: workspace_id,
    parentId: parent_id,
    createdByType: created_by_type,
    createdById: created_by_id,
    createdAt: created_at,
    updatedAt: updated_at,
  }));

export const DocFolderListSchema = z.object({
  folders: z.array(DocFolderSchema).nullish().transform((items) => items ?? []),
});

export type DocFolder = z.infer<typeof DocFolderSchema>;
export type DocFolderList = z.infer<typeof DocFolderListSchema>;

export interface CreateDocFolderInput {
  name: string;
  parentId?: string | null;
  position?: number;
}

export function createDocFolderBody(input: CreateDocFolderInput) {
  return {
    name: input.name,
    ...(input.parentId !== undefined ? { parent_id: input.parentId } : {}),
    ...(input.position !== undefined ? { position: input.position } : {}),
  };
}

export interface UpdateDocFolderInput {
  name?: string;
  position?: number;
}

export function updateDocFolderBody(input: UpdateDocFolderInput) {
  return {
    ...(input.name !== undefined ? { name: input.name } : {}),
    ...(input.position !== undefined ? { position: input.position } : {}),
  };
}

export interface MoveDocFolderInput {
  parentId: string | null;
  position?: number;
}

export function moveDocFolderBody(input: MoveDocFolderInput) {
  return {
    parent_id: input.parentId,
    ...(input.position !== undefined ? { position: input.position } : {}),
  };
}

export interface RollbackDocInput {
  targetRevision: number;
  expectedRevision: number;
}

export function rollbackDocBody(input: RollbackDocInput) {
  return {
    target_revision: input.targetRevision,
    expected_revision: input.expectedRevision,
  };
}

export interface CreateDocCommentInput {
  body: string;
  parentId?: string | null;
  anchorQuote?: string;
  anchorPrefix?: string;
  anchorSuffix?: string;
  mentionAgentId?: string | null;
}

export function createDocCommentBody(input: CreateDocCommentInput) {
  return {
    body: input.body,
    ...(input.parentId !== undefined ? { parent_id: input.parentId } : {}),
    ...(input.anchorQuote !== undefined ? { anchor_quote: input.anchorQuote } : {}),
    ...(input.anchorPrefix !== undefined ? { anchor_prefix: input.anchorPrefix } : {}),
    ...(input.anchorSuffix !== undefined ? { anchor_suffix: input.anchorSuffix } : {}),
    ...(input.mentionAgentId !== undefined ? { mention_agent_id: input.mentionAgentId } : {}),
  };
}

export const DocRecoveredDraftSummarySchema = z
  .object({
    id: z.string(),
    epoch: z.string(),
    updated_at: z.string().nullish(),
  })
  .transform(({ updated_at, ...rest }) => ({
    ...rest,
    updatedAt: updated_at ?? null,
  }));

export type DocRecoveredDraftSummary = z.infer<typeof DocRecoveredDraftSummarySchema>;

export const DocRecoveredDraftListSchema = z.array(DocRecoveredDraftSummarySchema);

export interface UpdateDocCommentInput {
  body?: string;
  resolved?: boolean;
}

export function updateDocCommentBody(input: UpdateDocCommentInput) {
  return {
    ...(input.body !== undefined ? { body: input.body } : {}),
    ...(input.resolved !== undefined ? { resolved: input.resolved } : {}),
  };
}
