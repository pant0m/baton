import { z } from "zod";
import { timestamp } from "../api/work-fields";

const attachmentFields = z.object({
  id: z.string(),
  filename: z.string(),
  content_type: z.string(),
  size: z.number().int().nonnegative(),
  url: z.string(),
  created_at: timestamp,
});

function mapAttachment<T extends z.infer<typeof attachmentFields>>({ content_type, created_at, ...attachment }: T) {
  return { ...attachment, contentType: content_type, createdAt: created_at };
}

export const AttachmentSchema = attachmentFields.transform(mapAttachment);
export const IssueAttachmentSchema = attachmentFields.extend({ comment_id: z.string().nullable() })
  .transform(({ comment_id, ...attachment }) => ({ ...mapAttachment(attachment), commentId: comment_id }));
export const IssueAttachmentListSchema = z.object({ attachments: z.array(IssueAttachmentSchema) });
export const AttachmentPreviewSchema = attachmentFields.extend({
  kind: z.enum(["text", "csv"]).catch("text"),
  content: z.string(),
  truncated: z.boolean().default(false),
}).transform(({ kind, content, truncated, ...file }) => ({ ...mapAttachment(file), kind, content, truncated }));
export type Attachment = z.infer<typeof AttachmentSchema>;
export type AttachmentPreview = z.infer<typeof AttachmentPreviewSchema>;
export type IssueAttachment = z.infer<typeof IssueAttachmentSchema>;
export type IssueAttachmentList = z.infer<typeof IssueAttachmentListSchema> & { truncated: boolean };
