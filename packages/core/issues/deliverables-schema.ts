import { z } from "zod";
import { timestamp, withUnknown } from "../api/work-fields";

export const DELIVERABLE_KINDS = ["document", "file", "report", "spreadsheet", "link"] as const;
export type DeliverableKindInput = (typeof DELIVERABLE_KINDS)[number];

export const DeliverableKindSchema = withUnknown(DELIVERABLE_KINDS);
export type DeliverableKind = z.infer<typeof DeliverableKindSchema>;

export const DeliverableActorTypeSchema = withUnknown(["member", "agent", "squad"]);
export type DeliverableActorType = z.infer<typeof DeliverableActorTypeSchema>;

export const IssueDeliverableVersionSchema = z
  .object({
    id: z.string(),
    deliverable_id: z.string(),
    issue_id: z.string(),
    version: z.number().int().positive(),
    attachment_id: z.string().nullish().transform((value) => value ?? null),
    doc_id: z.string().nullish().transform((value) => value ?? null),
    doc_revision: z.number().int().nullish().transform((value) => value ?? null),
    external_url: z.string().nullish().transform((value) => value ?? ""),
    filename: z.string().nullish().transform((value) => value ?? ""),
    content_type: z.string().nullish().transform((value) => value ?? ""),
    size: z.number().int().nonnegative().nullish().transform((value) => value ?? 0),
    change_note: z.string().nullish().transform((value) => value ?? ""),
    author_type: DeliverableActorTypeSchema.nullish().transform((value) => value ?? "unknown"),
    author_id: z.string().nullish().transform((value) => value ?? ""),
    created_at: timestamp,
  })
  .transform(({
    deliverable_id,
    issue_id,
    attachment_id,
    doc_id,
    doc_revision,
    external_url,
    content_type,
    change_note,
    author_type,
    author_id,
    created_at,
    ...version
  }) => ({
    ...version,
    deliverableId: deliverable_id,
    issueId: issue_id,
    attachmentId: attachment_id,
    docId: doc_id,
    docRevision: doc_revision,
    externalUrl: external_url,
    contentType: content_type,
    changeNote: change_note,
    authorType: author_type,
    authorId: author_id,
    createdAt: created_at,
  }));

export const IssueDeliverableSchema = z
  .object({
    id: z.string(),
    workspace_id: z.string(),
    issue_id: z.string(),
    slot_key: z.string().nullish().transform((value) => value ?? ""),
    title: z.string(),
    kind: DeliverableKindSchema.nullish().transform((value) => value ?? "file"),
    current_version: z.number().int().positive(),
    current_attachment_id: z.string().nullish().transform((value) => value ?? null),
    current_doc_id: z.string().nullish().transform((value) => value ?? null),
    current_doc_revision: z.number().int().nullish().transform((value) => value ?? null),
    current_url: z.string().nullish().transform((value) => value ?? ""),
    current_filename: z.string().nullish().transform((value) => value ?? ""),
    current_content_type: z.string().nullish().transform((value) => value ?? ""),
    current_size: z.number().int().nonnegative().nullish().transform((value) => value ?? 0),
    accepted_version: z.number().int().nullish().transform((value) => value ?? null),
    accepted_review_id: z.string().nullish().transform((value) => value ?? null),
    accepted_at: timestamp.nullish().transform((value) => value ?? null),
    created_by_type: DeliverableActorTypeSchema.nullish().transform((value) => value ?? "unknown"),
    created_by_id: z.string().nullish().transform((value) => value ?? ""),
    created_at: timestamp,
    updated_at: timestamp,
    versions: z.array(IssueDeliverableVersionSchema).nullish().transform((items) => items ?? []),
  })
  .transform(({
    workspace_id,
    issue_id,
    slot_key,
    current_version,
    current_attachment_id,
    current_doc_id,
    current_doc_revision,
    current_url,
    current_filename,
    current_content_type,
    current_size,
    accepted_version,
    accepted_review_id,
    accepted_at,
    created_by_type,
    created_by_id,
    created_at,
    updated_at,
    ...deliverable
  }) => ({
    ...deliverable,
    workspaceId: workspace_id,
    issueId: issue_id,
    slotKey: slot_key,
    currentVersion: current_version,
    currentAttachmentId: current_attachment_id,
    currentDocId: current_doc_id,
    currentDocRevision: current_doc_revision,
    currentUrl: current_url,
    currentFilename: current_filename,
    currentContentType: current_content_type,
    currentSize: current_size,
    acceptedVersion: accepted_version,
    acceptedReviewId: accepted_review_id,
    acceptedAt: accepted_at,
    createdByType: created_by_type,
    createdById: created_by_id,
    createdAt: created_at,
    updatedAt: updated_at,
  }));

export const IssueDeliverableListSchema = z.object({
  deliverables: z.array(IssueDeliverableSchema).nullish().transform((items) => items ?? []),
});

export const DeleteIssueDeliverableResultSchema = z.object({
  deleted: z.boolean().optional().default(true),
});

const IssueDeliverableEnvelopeSchema = z
  .object({ deliverable: IssueDeliverableSchema })
  .transform(({ deliverable }) => deliverable);

export function parseIssueDeliverableResponse(data: unknown): IssueDeliverable {
  const envelope = IssueDeliverableEnvelopeSchema.safeParse(data);
  if (envelope.success) return envelope.data;
  return IssueDeliverableSchema.parse(data);
}

export type IssueDeliverableVersion = z.infer<typeof IssueDeliverableVersionSchema>;
export type IssueDeliverable = z.infer<typeof IssueDeliverableSchema>;
export type IssueDeliverableList = z.infer<typeof IssueDeliverableListSchema>;
export type DeleteIssueDeliverableResult = z.infer<typeof DeleteIssueDeliverableResultSchema>;

export interface CreateIssueDeliverableInput {
  slotKey?: string;
  title: string;
  kind?: DeliverableKindInput;
  attachmentId?: string | null;
  docId?: string | null;
  externalUrl?: string;
  changeNote?: string;
}

export function createIssueDeliverableBody(input: CreateIssueDeliverableInput) {
  return {
    ...(input.slotKey !== undefined ? { slot_key: input.slotKey } : {}),
    title: input.title,
    ...(input.kind !== undefined ? { kind: input.kind } : {}),
    ...(input.attachmentId !== undefined ? { attachment_id: input.attachmentId } : {}),
    ...(input.docId !== undefined ? { doc_id: input.docId } : {}),
    ...(input.externalUrl !== undefined ? { external_url: input.externalUrl } : {}),
    ...(input.changeNote !== undefined ? { change_note: input.changeNote } : {}),
  };
}

export interface CreateIssueDeliverableVersionInput {
  title?: string;
  attachmentId?: string | null;
  docId?: string | null;
  externalUrl?: string;
  changeNote?: string;
}

export function createIssueDeliverableVersionBody(input: CreateIssueDeliverableVersionInput) {
  return {
    ...(input.title !== undefined ? { title: input.title } : {}),
    ...(input.attachmentId !== undefined ? { attachment_id: input.attachmentId } : {}),
    ...(input.docId !== undefined ? { doc_id: input.docId } : {}),
    ...(input.externalUrl !== undefined ? { external_url: input.externalUrl } : {}),
    ...(input.changeNote !== undefined ? { change_note: input.changeNote } : {}),
  };
}

/** Builds the stable deliverable download URL (`?version=K` for byte-exact historical version downloads). */
export function deliverableDownloadUrl(
  apiBase: string | undefined,
  id: string,
  version?: number | null,
): string {
  const base = (apiBase ?? "").replace(/\/+$/u, "");
  const path = `${base}/api/deliverables/${encodeURIComponent(id)}/download`;
  return version != null ? `${path}?version=${encodeURIComponent(String(version))}` : path;
}
