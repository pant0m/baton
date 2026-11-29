import {
  chatQueryOptions,
  issueQueryOptions,
  issueReviewsQuery,
  paths,
  type ApiClient,
  type RealtimeWebSocket,
} from "@baton/core";
import {
  RealtimeProvider,
  useApi,
  useAuth,
  useDesktopBridge,
  useDesktopState,
  useNavigation,
  useWorkspace,
  type DesktopBridge,
} from "@baton/views";
import { t } from "@baton/views/i18n";
import { useQueryClient, type QueryClient } from "@tanstack/react-query";
import { useEffect, useMemo, useRef, type ReactNode } from "react";

const MAX_SEEN_KEYS = 512;
const RECENT_REVIEW_WINDOW_MS = 60_000;

interface NotificationRuntimeContext {
  bridge: DesktopBridge | null;
  notificationsEnabled: boolean;
  workspaceId: string;
  workspaceSlug: string;
  currentUserId: string;
  api: ApiClient;
  queryClient: QueryClient;
}

interface IssueStateSnapshot {
  statusKey: string;
  assigneeId: string | null;
}

function getRealtimeUrl(workspaceId: string): string {
  const origin = window.location.origin;
  const wsOrigin = origin.startsWith("https://")
    ? `wss://${origin.slice("https://".length)}`
    : origin.startsWith("http://")
      ? `ws://${origin.slice("http://".length)}`
      : `ws://${window.location.host}`;
  return `${wsOrigin}/api/realtime?workspace_id=${encodeURIComponent(workspaceId)}`;
}

function isObjectRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null;
}

function readOptionalString(record: Record<string, unknown>, key: string): string | null {
  const value = record[key];
  return typeof value === "string" && value.length > 0 ? value : null;
}

function rememberBoundedKey(seen: Set<string>, key: string): boolean {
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

function rememberIssueSnapshot(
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

function shouldDeliverNotification(
  route: string,
  actorType: string | null,
  actorId: string | null,
  currentUserId: string,
): boolean {
  if (typeof document === "undefined" || typeof window === "undefined") {
    return false;
  }
  const unfocusedOrMinimized = document.visibilityState === "hidden" || !document.hasFocus();
  if (unfocusedOrMinimized) {
    return true;
  }
  if (actorType === "member" && actorId === currentUserId) {
    return false;
  }
  return window.location.pathname !== route;
}

async function handleRunChangedEvent(
  ctx: NotificationRuntimeContext,
  seen: Set<string>,
  payload: Record<string, unknown>,
  actorType: string | null,
  actorId: string | null,
): Promise<void> {
  if (!ctx.bridge) return;
  const runId = readOptionalString(payload, "id");
  const status = readOptionalString(payload, "status");
  if (!runId || (status !== "completed" && status !== "failed")) {
    return;
  }

  const dedupeKey = `${runId}:${status}`;
  if (!rememberBoundedKey(seen, dedupeKey)) {
    return;
  }

  const scope = readOptionalString(payload, "scope");
  const chatId = readOptionalString(payload, "chat_id");
  const issueId = readOptionalString(payload, "issue_id");

  if (scope === "chat" || chatId !== null) {
    if (!chatId) return;
    const route = paths.chat(ctx.workspaceSlug, chatId);
    if (!shouldDeliverNotification(route, actorType, actorId, ctx.currentUserId)) {
      return;
    }

    let chatTitle = "";
    try {
      const detail = await ctx.queryClient.fetchQuery(
        chatQueryOptions(ctx.api, ctx.workspaceId, chatId, { limit: 1 }),
      );
      chatTitle = detail.chat.title.trim();
    } catch {
      // Fallback to generic chat notification copy when detail query fails.
    }

    const title =
      status === "completed"
        ? t("desktopNotifyChatRunCompletedTitle")
        : t("desktopNotifyChatRunFailedTitle");
    const body =
      status === "completed"
        ? chatTitle
          ? t("desktopNotifyChatRunCompletedBody", { title: chatTitle })
          : t("desktopNotifyChatRunCompletedFallbackBody")
        : chatTitle
          ? t("desktopNotifyChatRunFailedBody", { title: chatTitle })
          : t("desktopNotifyChatRunFailedFallbackBody");

    await ctx.bridge.notify({ title, body, route });
    return;
  }

  if (!issueId) return;

  let identifier = "";
  let issueTitle = "";
  try {
    const issue = await ctx.queryClient.fetchQuery(
      issueQueryOptions(ctx.api, ctx.workspaceId, issueId),
    );
    identifier = issue.identifier;
    issueTitle = issue.title.trim();
  } catch {
    // Fallback to issueId route and generic notification copy when issue lookup fails.
  }

  const route = paths.issue(ctx.workspaceSlug, identifier || issueId);
  if (!shouldDeliverNotification(route, actorType, actorId, ctx.currentUserId)) {
    return;
  }

  const title =
    status === "completed"
      ? identifier
        ? t("desktopNotifyIssueRunCompletedTitle", { identifier })
        : t("desktopNotifyIssueRunCompletedFallbackTitle")
      : identifier
        ? t("desktopNotifyIssueRunFailedTitle", { identifier })
        : t("desktopNotifyIssueRunFailedFallbackTitle");
  const body =
    status === "completed"
      ? issueTitle
        ? t("desktopNotifyIssueRunCompletedBody", { title: issueTitle })
        : t("desktopNotifyIssueRunCompletedFallbackBody")
      : issueTitle
        ? t("desktopNotifyIssueRunFailedBody", { title: issueTitle })
        : t("desktopNotifyIssueRunFailedFallbackBody");

  await ctx.bridge.notify({ title, body, route });
}

async function handleIssueReviewGateEvent(
  ctx: NotificationRuntimeContext,
  seen: Set<string>,
  issueSnapshots: Map<string, IssueStateSnapshot>,
  payload: Record<string, unknown>,
  actorType: string | null,
  actorId: string | null,
): Promise<void> {
  if (!ctx.bridge) return;
  const issueId = readOptionalString(payload, "id");
  const statusKey = readOptionalString(payload, "status_key");
  if (!issueId || !statusKey) return;

  const rawAssignee = payload["assignee"];
  const assigneeType = isObjectRecord(rawAssignee) ? readOptionalString(rawAssignee, "type") : null;
  const assigneeId = isObjectRecord(rawAssignee) ? readOptionalString(rawAssignee, "id") : null;
  const previous = rememberIssueSnapshot(issueSnapshots, issueId, {
    statusKey,
    assigneeId: assigneeType === "member" ? assigneeId : null,
  });

  const projectId = readOptionalString(payload, "project_id");
  if (!projectId || assigneeType !== "member" || !assigneeId) {
    return;
  }
  if (previous && previous.statusKey === statusKey && previous.assigneeId === assigneeId) {
    return;
  }

  const identifier = readOptionalString(payload, "identifier") ?? "";
  const issueTitle = (readOptionalString(payload, "title") ?? "").trim();
  const route = paths.issue(ctx.workspaceSlug, identifier || issueId);

  if (!shouldDeliverNotification(route, actorType, actorId, ctx.currentUserId)) {
    return;
  }

  try {
    const reviewList = await ctx.queryClient.fetchQuery({
      ...issueReviewsQuery(ctx.api, ctx.workspaceId, issueId),
      staleTime: 0,
    });
    const latestRound = reviewList.reviews[0];
    if (
      !latestRound ||
      latestRound.state !== "pending" ||
      latestRound.statusKey !== statusKey ||
      latestRound.invalidatedAt !== null
    ) {
      return;
    }

    const observedTransition =
      previous !== undefined &&
      (previous.statusKey !== statusKey || previous.assigneeId !== assigneeId);
    const submittedMs = Date.parse(latestRound.submittedAt);
    const recentlySubmitted =
      Number.isFinite(submittedMs) && Math.abs(Date.now() - submittedMs) <= RECENT_REVIEW_WINDOW_MS;
    if (!observedTransition && !recentlySubmitted) {
      return;
    }

    if (
      latestRound.reviewerId !== ctx.currentUserId &&
      latestRound.submittedBy.type === "member" &&
      latestRound.submittedBy.id === ctx.currentUserId
    ) {
      return;
    }

    const dedupeKey = `review:${latestRound.id}:${latestRound.reviewerId}`;
    if (!rememberBoundedKey(seen, dedupeKey)) {
      return;
    }

    await ctx.bridge.notify({
      title: identifier
        ? t("desktopNotifyReviewGateTitle", { identifier })
        : t("desktopNotifyReviewGateFallbackTitle"),
      body: t("desktopNotifyReviewGateBody", {
        title: issueTitle || identifier || issueId,
      }),
      route,
    });
  } catch {
    // Ignore transient review lookup failures during disconnect/workspace switches.
  }
}

export function DesktopRealtime({ children }: { children: ReactNode }) {
  const bridge = useDesktopBridge();
  const desktopState = useDesktopState(bridge);
  const workspace = useWorkspace();
  const { me } = useAuth();
  const api = useApi();
  const queryClient = useQueryClient();
  const { push } = useNavigation();

  const seenNotificationsRef = useRef<Set<string>>(new Set());
  const issueSnapshotsRef = useRef<Map<string, IssueStateSnapshot>>(new Map());
  const runtimeContextRef = useRef<NotificationRuntimeContext>({
    bridge,
    notificationsEnabled: desktopState?.notificationsEnabled ?? true,
    workspaceId: workspace.id,
    workspaceSlug: workspace.slug,
    currentUserId: me.user.id,
    api,
    queryClient,
  });

  useEffect(() => {
    runtimeContextRef.current = {
      bridge,
      notificationsEnabled: desktopState?.notificationsEnabled ?? true,
      workspaceId: workspace.id,
      workspaceSlug: workspace.slug,
      currentUserId: me.user.id,
      api,
      queryClient,
    };
  }, [api, bridge, desktopState?.notificationsEnabled, me.user.id, queryClient, workspace.id, workspace.slug]);

  useEffect(() => {
    seenNotificationsRef.current.clear();
    issueSnapshotsRef.current.clear();
  }, [workspace.id]);

  useEffect(() => {
    if (!bridge?.onNavigate) return;
    return bridge.onNavigate((route) => {
      const trimmed = route.trim();
      if (!trimmed) return;
      push(trimmed.startsWith("/") ? trimmed : `/${trimmed}`);
    });
  }, [bridge, push]);

  const WebSocketImpl = useMemo(() => {
    return class DesktopNotificationWebSocket implements RealtimeWebSocket {
      private readonly inner: WebSocket;
      onopen: ((event: Event) => void) | null = null;
      onclose: ((event: CloseEvent) => void) | null = null;
      onerror: ((event: Event) => void) | null = null;
      onmessage: ((event: MessageEvent) => void) | null = null;

      constructor(url: string) {
        this.inner = new globalThis.WebSocket(url);
        this.inner.onopen = (event) => {
          this.onopen?.(event);
        };
        this.inner.onclose = (event) => {
          this.onclose?.(event);
        };
        this.inner.onerror = (event) => {
          this.onerror?.(event);
        };
        this.inner.onmessage = (event) => {
          this.onmessage?.(event);
          this.inspectRealtimeMessage(event.data);
        };
      }

      close(): void {
        this.inner.close();
      }

      private inspectRealtimeMessage(rawData: unknown): void {
        const ctx = runtimeContextRef.current;
        if (!ctx.bridge || !ctx.notificationsEnabled || typeof rawData !== "string") {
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
        if (!eventType || workspaceId !== ctx.workspaceId || !isObjectRecord(rawPayload)) {
          return;
        }

        const rawActor = parsed["actor"];
        const actorType = isObjectRecord(rawActor) ? readOptionalString(rawActor, "type") : null;
        const actorId = isObjectRecord(rawActor) ? readOptionalString(rawActor, "id") : null;

        if (eventType === "run:changed") {
          void handleRunChangedEvent(
            ctx,
            seenNotificationsRef.current,
            rawPayload,
            actorType,
            actorId,
          );
          return;
        }

        if (eventType === "issue:updated" || eventType === "issue:created") {
          void handleIssueReviewGateEvent(
            ctx,
            seenNotificationsRef.current,
            issueSnapshotsRef.current,
            rawPayload,
            actorType,
            actorId,
          );
        }
      }
    };
  }, []);

  return (
    <RealtimeProvider getUrl={getRealtimeUrl} WebSocketImpl={WebSocketImpl}>
      {children}
    </RealtimeProvider>
  );
}
