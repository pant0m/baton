import { z } from "zod";

export const NotificationPreferencesSchema = z.object({
  desktop_enabled: z.boolean(),
  run_completed: z.boolean(),
  run_failed: z.boolean(),
  review_requested: z.boolean(),
  comment_mentions: z.boolean(),
  issue_assigned: z.boolean(),
  // Servers from before this switch leave it out; chat replies then stay on.
  chat_replies: z.boolean().default(true),
}).transform(({
  desktop_enabled,
  run_completed,
  run_failed,
  review_requested,
  comment_mentions,
  issue_assigned,
  chat_replies,
}) => ({
  desktopEnabled: desktop_enabled,
  runCompleted: run_completed,
  runFailed: run_failed,
  reviewRequested: review_requested,
  commentMentions: comment_mentions,
  issueAssigned: issue_assigned,
  chatReplies: chat_replies,
}));

export type NotificationPreferences = z.infer<typeof NotificationPreferencesSchema>;

export const DEFAULT_NOTIFICATION_PREFERENCES: NotificationPreferences = {
  desktopEnabled: true,
  runCompleted: true,
  runFailed: true,
  reviewRequested: true,
  commentMentions: true,
  issueAssigned: true,
  chatReplies: true,
};

export type UpdateNotificationPreferencesInput = Partial<NotificationPreferences>;

export function updateNotificationPreferencesBody(input: UpdateNotificationPreferencesInput) {
  return {
    ...(input.desktopEnabled !== undefined ? { desktop_enabled: input.desktopEnabled } : {}),
    ...(input.runCompleted !== undefined ? { run_completed: input.runCompleted } : {}),
    ...(input.runFailed !== undefined ? { run_failed: input.runFailed } : {}),
    ...(input.reviewRequested !== undefined ? { review_requested: input.reviewRequested } : {}),
    ...(input.commentMentions !== undefined ? { comment_mentions: input.commentMentions } : {}),
    ...(input.issueAssigned !== undefined ? { issue_assigned: input.issueAssigned } : {}),
    ...(input.chatReplies !== undefined ? { chat_replies: input.chatReplies } : {}),
  };
}

const NotificationPreferencesEnvelopeSchema = z.union([
  z.object({ notification_preferences: NotificationPreferencesSchema })
    .transform(({ notification_preferences }) => notification_preferences),
  z.object({ preferences: NotificationPreferencesSchema })
    .transform(({ preferences }) => preferences),
]);

export function parseNotificationPreferencesResponse(data: unknown): NotificationPreferences {
  const envelope = NotificationPreferencesEnvelopeSchema.safeParse(data);
  if (envelope.success) return envelope.data;
  return NotificationPreferencesSchema.parse(data);
}
