import type { NotificationPreferences } from "@baton/core";

export const MAX_SEEN_KEYS = 512;
export const RECENT_REVIEW_WINDOW_MS = 60_000;

export interface IssueStateSnapshot {
  statusKey: string;
  assigneeId: string | null;
}

export interface NotificationIssueInfo {
  identifier: string;
  title: string;
  assigneeType: string | null;
  assigneeId: string | null;
}

export interface NotificationReviewRound {
  id: string;
  state: string;
  statusKey: string;
  invalidatedAt: string | null;
  submittedAt: string;
  reviewerId: string;
  submittedBy: { type: string; id: string };
}

export interface DesktopNotificationPayload {
  title: string;
  body: string;
  route: string;
}

export interface DesktopNotificationCopy {
  chatRunCompletedTitle: () => string;
  chatRunCompletedBody: (chatTitle: string) => string;
  chatRunFailedTitle: () => string;
  chatRunFailedBody: (chatTitle: string) => string;
  issueRunCompletedTitle: (identifier: string) => string;
  issueRunCompletedBody: (issueTitle: string) => string;
  issueRunFailedTitle: (identifier: string) => string;
  issueRunFailedBody: (issueTitle: string) => string;
  reviewGateTitle: (identifier: string) => string;
  reviewGateBody: (displayTitle: string) => string;
  issueAssignedTitle: (identifier: string) => string;
  issueAssignedBody: (displayTitle: string) => string;
  commentMentionTitle: (identifier: string, isMentioned: boolean) => string;
  commentMentionBody: (excerpt: string, fallbackTitle: string) => string;
}

export interface NotificationRuntimeAdapter {
  notificationsEnabled: boolean;
  preferences: NotificationPreferences;
  workspaceId: string;
  workspaceSlug: string;
  currentUserId: string;
  currentUserName: string;
  currentPathname: string;
  now?: () => number;
  isWindowUnfocused: () => boolean | null;
  buildChatRoute: (workspaceSlug: string, chatId: string) => string;
  buildIssueRoute: (workspaceSlug: string, issueRef: string) => string;
  fetchChatTitle: (chatId: string) => Promise<string>;
  fetchIssueInfo: (issueId: string) => Promise<NotificationIssueInfo | null>;
  getCachedIssueAssigneeId?: (issueId: string, identifier: string) => string | null | undefined;
  fetchLatestReview: (issueId: string) => Promise<NotificationReviewRound | null>;
  notify: (payload: DesktopNotificationPayload) => Promise<unknown>;
  onInboxChanged?: () => void | Promise<void>;
  copy: DesktopNotificationCopy;
}

export interface NotificationToggleSyncState {
  bridgeEnabled: boolean | null;
  serverEnabled: boolean | null;
}

export type NotificationToggleSyncAction =
  | { kind: "none" }
  | { kind: "update_bridge"; enabled: boolean }
  | { kind: "update_server"; enabled: boolean };

export function resolveNotificationToggleSync(
  previous: NotificationToggleSyncState,
  current: NotificationToggleSyncState,
): NotificationToggleSyncAction {
  if (current.bridgeEnabled === null || current.serverEnabled === null) {
    return { kind: "none" };
  }
  if (current.bridgeEnabled === current.serverEnabled) {
    return { kind: "none" };
  }
  const bridgeChanged =
    previous.bridgeEnabled !== null && previous.bridgeEnabled !== current.bridgeEnabled;
  const serverChanged =
    previous.serverEnabled !== null && previous.serverEnabled !== current.serverEnabled;

  if (bridgeChanged && !serverChanged) {
    return { kind: "update_server", enabled: current.bridgeEnabled };
  }
  return { kind: "update_bridge", enabled: current.serverEnabled };
}

export interface NotificationTrackerState {
  seen: Set<string>;
  issueSnapshots: Map<string, IssueStateSnapshot>;
}

export function createNotificationTrackerState(): NotificationTrackerState {
  return {
    seen: new Set<string>(),
    issueSnapshots: new Map<string, IssueStateSnapshot>(),
  };
}

function isObjectRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null;
}

function readOptionalString(record: Record<string, unknown>, key: string): string | null {
  const value = record[key];
  return typeof value === "string" && value.length > 0 ? value : null;
}

export function normalizePathname(pathname: string): string {
  const trimmed = pathname.trim();
  if (!trimmed) return "/";
  const withoutQuery = trimmed.split(/[?#]/u, 1)[0] ?? trimmed;
  const prefixed = withoutQuery.startsWith("/") ? withoutQuery : `/${withoutQuery}`;
  return prefixed.length > 1 ? prefixed.replace(/\/+$/u, "") : prefixed;
}

function pathnamesMatch(activePathname: string, targetRoute: string): boolean {
  const left = normalizePathname(activePathname);
  const right = normalizePathname(targetRoute);
  if (left === right) return true;
  try {
    return decodeURIComponent(left) === decodeURIComponent(right);
  } catch {
    return false;
  }
}

export function rememberBoundedKey(seen: Set<string>, key: string): boolean {
  if (seen.has(key)) {
    return false;
  }
  if (seen.size >= MAX_SEEN_KEYS) {
    const oldest = seen.values().next().value;
    if (oldest !== undefined) {
      seen.delete(oldest);
    }
  }
  seen.add(key);
  return true;
}

export function rememberIssueSnapshot(
  map: Map<string, IssueStateSnapshot>,
  issueId: string,
  next: IssueStateSnapshot,
): IssueStateSnapshot | undefined {
  const previous = map.get(issueId);
  if (!map.has(issueId) && map.size >= MAX_SEEN_KEYS) {
    const oldest = map.keys().next().value;
    if (oldest !== undefined) {
      map.delete(oldest);
    }
  }
  map.set(issueId, next);
  return previous;
}

export function normalizeCommentExcerpt(body: string, maxLength = 120): string {
  const collapsed = body
    .replace(/\[([^\]]+)\]\(mention:\/\/[^)]+\)/gu, "$1")
    .replace(/!\[([^\]]*)\]\([^)]+\)/gu, "$1")
    .replace(/\[([^\]]+)\]\([^)]+\)/gu, "$1")
    .replace(/\s+/gu, " ")
    .trim();
  if (collapsed.length <= maxLength) {
    return collapsed;
  }
  return `${collapsed.slice(0, Math.max(0, maxLength - 1)).trimEnd()}…`;
}

export function commentMentionsUser(
  payload: Record<string, unknown>,
  body: string,
  currentUserId: string,
  currentUserName: string,
): boolean {
  const rawMentions = payload["mentions"];
  if (Array.isArray(rawMentions)) {
    for (const item of rawMentions) {
      if (
        isObjectRecord(item) &&
        readOptionalString(item, "type") === "member" &&
        readOptionalString(item, "id") === currentUserId
      ) {
        return true;
      }
    }
  }

  const rawMentionedUserIds = payload["mentioned_user_ids"];
  if (Array.isArray(rawMentionedUserIds)) {
    for (const id of rawMentionedUserIds) {
      if (typeof id === "string" && id === currentUserId) {
        return true;
      }
    }
  }

  if (body.includes(`mention://member/${currentUserId}`)) {
    return true;
  }

  const trimmedName = currentUserName.trim();
  if (trimmedName.length > 0) {
    const plain = normalizeCommentExcerpt(body, 2000);
    const escaped = trimmedName.replace(/[.*+?^${}()|[\]\\]/gu, "\\$&");
    const mentionPattern = new RegExp(`(?<![A-Za-z0-9_])@${escaped}(?![A-Za-z0-9_])`, "iu");
    if (mentionPattern.test(plain)) {
      return true;
    }
  }

  return false;
}

export function shouldDeliverNotification(
  ctx: Pick<NotificationRuntimeAdapter, "currentPathname" | "currentUserId" | "isWindowUnfocused">,
  route: string,
  actorType: string | null,
  actorId: string | null,
): boolean {
  const unfocusedOrMinimized = ctx.isWindowUnfocused();
  if (unfocusedOrMinimized === null) {
    return false;
  }
  if (unfocusedOrMinimized) {
    return true;
  }
  if (actorType === "member" && actorId === ctx.currentUserId) {
    return false;
  }
  return !pathnamesMatch(ctx.currentPathname, route);
}

function readIssueAssignee(payload: Record<string, unknown>): {
  assigneeType: string | null;
  assigneeId: string | null;
  memberAssigneeId: string | null;
} {
  const rawAssignee = payload["assignee"];
  if (isObjectRecord(rawAssignee)) {
    const assigneeType = readOptionalString(rawAssignee, "type");
    const assigneeId = readOptionalString(rawAssignee, "id");
    return {
      assigneeType,
      assigneeId,
      memberAssigneeId: assigneeType === "member" ? assigneeId : null,
    };
  }
  const flatAssigneeId = readOptionalString(payload, "assignee_id");
  const flatAssigneeType = readOptionalString(payload, "assignee_type") ?? (flatAssigneeId ? "member" : null);
  return {
    assigneeType: flatAssigneeType,
    assigneeId: flatAssigneeId,
    memberAssigneeId: flatAssigneeType === "member" ? flatAssigneeId : null,
  };
}

async function handleRunChangedEvent(
  ctx: NotificationRuntimeAdapter,
  seen: Set<string>,
  payload: Record<string, unknown>,
  actorType: string | null,
  actorId: string | null,
): Promise<void> {
  const runId = readOptionalString(payload, "id");
  const status = readOptionalString(payload, "status");
  const isCompleted = status === "completed" || status === "succeeded";
  const isFailed = status === "failed";
  if (!runId || (!isCompleted && !isFailed)) {
    return;
  }
  if (isCompleted && payload["silent"] === true) {
    return;
  }

  const scope = readOptionalString(payload, "scope");
  const chatId = readOptionalString(payload, "chat_id");
  const issueId = readOptionalString(payload, "issue_id");
  const isChat = scope === "chat" || chatId !== null;

  // A finished or failed chat run is a chat reply, which has its own switch.
  if (isChat ? !ctx.preferences.chatReplies : isCompleted ? !ctx.preferences.runCompleted : !ctx.preferences.runFailed) {
    return;
  }

  const dedupeKey = `${runId}:${isCompleted ? "completed" : "failed"}`;
  if (!rememberBoundedKey(seen, dedupeKey)) {
    return;
  }

  if (isChat) {
    if (!chatId) return;
    const route = ctx.buildChatRoute(ctx.workspaceSlug, chatId);
    if (!shouldDeliverNotification(ctx, route, actorType, actorId)) {
      return;
    }

    let chatTitle = "";
    try {
      chatTitle = (await ctx.fetchChatTitle(chatId)).trim();
    } catch {
      // Fallback to generic chat notification copy when detail query fails.
    }

    const title = isCompleted
      ? ctx.copy.chatRunCompletedTitle()
      : ctx.copy.chatRunFailedTitle();
    const body = isCompleted
      ? ctx.copy.chatRunCompletedBody(chatTitle)
      : ctx.copy.chatRunFailedBody(chatTitle);

    await ctx.notify({ title, body, route });
    return;
  }

  if (!issueId) return;

  let identifier = "";
  let issueTitle = "";
  try {
    const issue = await ctx.fetchIssueInfo(issueId);
    if (issue) {
      identifier = issue.identifier;
      issueTitle = issue.title.trim();
    }
  } catch {
    // Fallback to issueId route and generic notification copy when issue lookup fails.
  }

  const route = ctx.buildIssueRoute(ctx.workspaceSlug, identifier || issueId);
  if (!shouldDeliverNotification(ctx, route, actorType, actorId)) {
    return;
  }

  const title = isCompleted
    ? ctx.copy.issueRunCompletedTitle(identifier)
    : ctx.copy.issueRunFailedTitle(identifier);
  const body = isCompleted
    ? ctx.copy.issueRunCompletedBody(issueTitle)
    : ctx.copy.issueRunFailedBody(issueTitle);

  await ctx.notify({ title, body, route });
}

async function maybeNotifyReviewGate(
  ctx: NotificationRuntimeAdapter,
  seen: Set<string>,
  previous: IssueStateSnapshot | undefined,
  issueId: string,
  statusKey: string,
  projectId: string | null,
  assigneeType: string | null,
  assigneeId: string | null,
  identifier: string,
  issueTitle: string,
  route: string,
  actorType: string | null,
  actorId: string | null,
): Promise<boolean> {
  if (!ctx.preferences.reviewRequested) {
    return false;
  }
  if (!projectId || assigneeType !== "member" || !assigneeId) {
    return false;
  }
  if (previous && previous.statusKey === statusKey && previous.assigneeId === assigneeId) {
    return false;
  }
  if (!shouldDeliverNotification(ctx, route, actorType, actorId)) {
    return false;
  }

  try {
    const latestRound = await ctx.fetchLatestReview(issueId);
    if (
      !latestRound ||
      latestRound.state !== "pending" ||
      latestRound.statusKey !== statusKey ||
      latestRound.invalidatedAt !== null
    ) {
      return false;
    }

    const observedTransition =
      previous !== undefined &&
      (previous.statusKey !== statusKey || previous.assigneeId !== assigneeId);
    const submittedMs = Date.parse(latestRound.submittedAt);
    const nowMs = ctx.now ? ctx.now() : Date.now();
    const recentlySubmitted =
      Number.isFinite(submittedMs) && Math.abs(nowMs - submittedMs) <= RECENT_REVIEW_WINDOW_MS;
    if (!observedTransition && !recentlySubmitted) {
      return false;
    }

    if (
      latestRound.reviewerId !== ctx.currentUserId &&
      latestRound.submittedBy.type === "member" &&
      latestRound.submittedBy.id === ctx.currentUserId
    ) {
      return false;
    }

    const dedupeKey = `review:${latestRound.id}:${latestRound.reviewerId}`;
    if (!rememberBoundedKey(seen, dedupeKey)) {
      return false;
    }

    await ctx.notify({
      title: ctx.copy.reviewGateTitle(identifier),
      body: ctx.copy.reviewGateBody(issueTitle || identifier || issueId),
      route,
    });
    return true;
  } catch {
    // Ignore transient review lookup failures during disconnect/workspace switches.
    return false;
  }
}

async function handleIssueEvent(
  ctx: NotificationRuntimeAdapter,
  state: NotificationTrackerState,
  eventType: "issue:created" | "issue:updated",
  payload: Record<string, unknown>,
  actorType: string | null,
  actorId: string | null,
  allowDelivery: boolean,
): Promise<void> {
  const issueId = readOptionalString(payload, "id");
  const statusKey = readOptionalString(payload, "status_key");
  if (!issueId || !statusKey) return;

  const { assigneeType, assigneeId, memberAssigneeId } = readIssueAssignee(payload);
  const identifier = readOptionalString(payload, "identifier") ?? "";
  const cachedAssigneeId = state.issueSnapshots.has(issueId)
    ? undefined
    : ctx.getCachedIssueAssigneeId?.(issueId, identifier);
  const previous = rememberIssueSnapshot(state.issueSnapshots, issueId, {
    statusKey,
    assigneeId: memberAssigneeId,
  });

  if (!allowDelivery) {
    return;
  }

  const projectId = readOptionalString(payload, "project_id");
  const issueTitle = (readOptionalString(payload, "title") ?? "").trim();
  const route = ctx.buildIssueRoute(ctx.workspaceSlug, identifier || issueId);

  const notifiedReviewGate = await maybeNotifyReviewGate(
    ctx,
    state.seen,
    previous,
    issueId,
    statusKey,
    projectId,
    assigneeType,
    assigneeId,
    identifier,
    issueTitle,
    route,
    actorType,
    actorId,
  );
  if (notifiedReviewGate || !ctx.preferences.issueAssigned) {
    return;
  }

  if (memberAssigneeId !== ctx.currentUserId) {
    return;
  }
  if (actorType === "member" && actorId === ctx.currentUserId) {
    return;
  }

  const wasAlreadyAssignedToMe =
    previous !== undefined
      ? previous.assigneeId === ctx.currentUserId
      : eventType === "issue:updated" && cachedAssigneeId === ctx.currentUserId;
  if (wasAlreadyAssignedToMe) {
    return;
  }

  if (!shouldDeliverNotification(ctx, route, actorType, actorId)) {
    return;
  }

  const updatedAt = readOptionalString(payload, "updated_at") ?? statusKey;
  const dedupeKey = `assigned:${issueId}:${ctx.currentUserId}:${updatedAt}`;
  if (!rememberBoundedKey(state.seen, dedupeKey)) {
    return;
  }

  await ctx.notify({
    title: ctx.copy.issueAssignedTitle(identifier),
    body: ctx.copy.issueAssignedBody(issueTitle || identifier || issueId),
    route,
  });
}

async function handleCommentCreatedEvent(
  ctx: NotificationRuntimeAdapter,
  state: NotificationTrackerState,
  payload: Record<string, unknown>,
  actorType: string | null,
  actorId: string | null,
): Promise<void> {
  if (!ctx.preferences.commentMentions) {
    return;
  }
  if (payload["deleted"] === true) {
    return;
  }

  const commentId = readOptionalString(payload, "id");
  const issueId = readOptionalString(payload, "issue_id");
  if (!commentId || !issueId) {
    return;
  }

  const rawAuthor = payload["author"];
  const authorType =
    (isObjectRecord(rawAuthor) ? readOptionalString(rawAuthor, "type") : null) ??
    readOptionalString(payload, "author_type") ??
    actorType;
  const authorId =
    (isObjectRecord(rawAuthor) ? readOptionalString(rawAuthor, "id") : null) ??
    readOptionalString(payload, "author_id") ??
    actorId;

  if (authorType === "member" && authorId === ctx.currentUserId) {
    return;
  }

  const body = readOptionalString(payload, "body") ?? "";
  const isMentioned = commentMentionsUser(payload, body, ctx.currentUserId, ctx.currentUserName);

  let identifier = "";
  let issueTitle = "";
  let issueAssigneeId: string | null | undefined = state.issueSnapshots.get(issueId)?.assigneeId;
  try {
    const issue = await ctx.fetchIssueInfo(issueId);
    if (issue) {
      identifier = issue.identifier;
      issueTitle = issue.title.trim();
      issueAssigneeId = issue.assigneeType === "member" ? issue.assigneeId : null;
    }
  } catch {
    // Fallback to snapshot assignee and issueId route when issue lookup fails.
  }

  const isAssignedToMe = issueAssigneeId === ctx.currentUserId;
  if (!isMentioned && !isAssignedToMe) {
    return;
  }

  const route = ctx.buildIssueRoute(ctx.workspaceSlug, identifier || issueId);
  if (!shouldDeliverNotification(ctx, route, authorType, authorId)) {
    return;
  }

  const dedupeKey = `comment:${commentId}`;
  if (!rememberBoundedKey(state.seen, dedupeKey)) {
    return;
  }

  const excerpt = normalizeCommentExcerpt(body);
  await ctx.notify({
    title: ctx.copy.commentMentionTitle(identifier, isMentioned),
    body: ctx.copy.commentMentionBody(excerpt, issueTitle || identifier || issueId),
    route,
  });
}

export async function processRealtimeNotificationMessage(
  ctx: NotificationRuntimeAdapter,
  state: NotificationTrackerState,
  rawData: unknown,
): Promise<void> {
  if (typeof rawData !== "string") {
    return;
  }
  let parsed: unknown;
  try {
    parsed = JSON.parse(rawData);
  } catch {
    return;
  }
  if (!isObjectRecord(parsed)) return;

  const eventType = readOptionalString(parsed, "type");
  const workspaceId = readOptionalString(parsed, "workspace_id");
  const rawPayload = parsed["payload"];
  if (!eventType || workspaceId !== ctx.workspaceId) {
    return;
  }

  if (eventType === "inbox:changed") {
    await ctx.onInboxChanged?.();
    return;
  }

  if (!isObjectRecord(rawPayload)) {
    return;
  }

  const rawActor = parsed["actor"];
  const actorType = isObjectRecord(rawActor) ? readOptionalString(rawActor, "type") : null;
  const actorId = isObjectRecord(rawActor) ? readOptionalString(rawActor, "id") : null;
  const masterEnabled = ctx.notificationsEnabled && ctx.preferences.desktopEnabled;

  if (eventType === "issue:updated" || eventType === "issue:created") {
    await handleIssueEvent(
      ctx,
      state,
      eventType,
      rawPayload,
      actorType,
      actorId,
      masterEnabled,
    );
    return;
  }

  if (!masterEnabled) {
    return;
  }

  if (eventType === "run:changed") {
    await handleRunChangedEvent(ctx, state.seen, rawPayload, actorType, actorId);
    return;
  }

  if (eventType === "comment:created") {
    await handleCommentCreatedEvent(ctx, state, rawPayload, actorType, actorId);
  }
}
