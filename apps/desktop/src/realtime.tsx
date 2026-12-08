import {
  chatQueryOptions,
  DEFAULT_NOTIFICATION_PREFERENCES,
  issueQueryOptions,
  notificationKeys,
  notificationPreferencesQueryOptions,
  paths,
  refreshInbox,
  updateNotificationPreferences,
  workKeys,
  type ApiClient,
  type IssueDetail,
  type NotificationPreferences,
  type RealtimeWebSocket,
} from "@baton/core";
import { useApi } from "@baton/views/platform/api-context";
import { useAuth } from "@baton/views/platform/auth-context";
import { useDesktopBridge, useDesktopState, type DesktopBridge } from "@baton/views/platform/desktop-bridge";
import { useNavigation } from "@baton/views/platform/navigation";
import { PersonalRealtimeProvider, RealtimeProvider } from "@baton/views/platform/realtime";
import { useWorkspace } from "@baton/views/platform/workspace-guard";
import { t } from "@baton/views/i18n";
import { useQuery, useQueryClient, type QueryClient } from "@tanstack/react-query";
import { useEffect, useMemo, useRef, type ReactNode } from "react";
import {
  createNotificationTrackerState,
  processRealtimeNotificationMessage,
  resolveNotificationToggleSync,
  type DesktopNotificationCopy,
  type NotificationRuntimeAdapter,
  type NotificationToggleSyncState,
  type NotificationTrackerState,
} from "./realtime-notifications";

interface NotificationRuntimeContext {
  bridge: DesktopBridge | null;
  notificationsEnabled: boolean;
  preferences: NotificationPreferences;
  workspaceId: string;
  workspaceSlug: string;
  currentUserId: string;
  currentUserName: string;
  currentPathname: string;
  api: ApiClient;
  queryClient: QueryClient;
}

const notificationCopy: DesktopNotificationCopy = {
  chatRunCompletedTitle: () => t("desktopNotifyChatRunCompletedTitle"),
  chatRunCompletedBody: (chatTitle) =>
    chatTitle
      ? t("desktopNotifyChatRunCompletedBody", { title: chatTitle })
      : t("desktopNotifyChatRunCompletedFallbackBody"),
  chatRunFailedTitle: () => t("desktopNotifyChatRunFailedTitle"),
  chatRunFailedBody: (chatTitle) =>
    chatTitle
      ? t("desktopNotifyChatRunFailedBody", { title: chatTitle })
      : t("desktopNotifyChatRunFailedFallbackBody"),
  issueRunCompletedTitle: (identifier) =>
    identifier
      ? t("desktopNotifyIssueRunCompletedTitle", { identifier })
      : t("desktopNotifyIssueRunCompletedFallbackTitle"),
  issueRunCompletedBody: (issueTitle) =>
    issueTitle
      ? t("desktopNotifyIssueRunCompletedBody", { title: issueTitle })
      : t("desktopNotifyIssueRunCompletedFallbackBody"),
  issueRunFailedTitle: (identifier) =>
    identifier
      ? t("desktopNotifyIssueRunFailedTitle", { identifier })
      : t("desktopNotifyIssueRunFailedFallbackTitle"),
  issueRunFailedBody: (issueTitle) =>
    issueTitle
      ? t("desktopNotifyIssueRunFailedBody", { title: issueTitle })
      : t("desktopNotifyIssueRunFailedFallbackBody"),
  reviewGateTitle: (identifier) =>
    identifier
      ? t("desktopNotifyReviewGateTitle", { identifier })
      : t("desktopNotifyReviewGateFallbackTitle"),
  reviewGateBody: (displayTitle) => t("desktopNotifyReviewGateBody", { title: displayTitle }),
  issueAssignedTitle: (identifier) =>
    identifier ? `${t("myIssuesAssigned")} · ${identifier}` : t("myIssuesAssigned"),
  issueAssignedBody: (displayTitle) => displayTitle,
  commentMentionTitle: (identifier, isMentioned) => {
    const label = isMentioned ? t("runTriggerMention") : t("runTriggerReply");
    return identifier ? `${label} · ${identifier}` : label;
  },
  commentMentionBody: (excerpt, fallbackTitle) => excerpt || fallbackTitle,
};

function getRealtimeUrl(workspaceId: string | null): string {
  const origin = window.location.origin;
  const wsOrigin = origin.startsWith("https://")
    ? `wss://${origin.slice("https://".length)}`
    : origin.startsWith("http://")
      ? `ws://${origin.slice("http://".length)}`
      : `ws://${window.location.host}`;
  const query = workspaceId === null ? "scope=personal" : `workspace_id=${encodeURIComponent(workspaceId)}`;
  return `${wsOrigin}/api/realtime?${query}`;
}

export function DesktopPersonalRealtime({ children }: { children: ReactNode }) {
  return <PersonalRealtimeProvider getUrl={() => getRealtimeUrl(null)}>{children}</PersonalRealtimeProvider>;
}

function resolveActivePathname(routerPathname: string): string {
  if (routerPathname) {
    return routerPathname;
  }
  if (typeof window === "undefined") {
    return "/";
  }
  if (window.location.hash.startsWith("#/")) {
    return window.location.hash.slice(1);
  }
  return window.location.pathname || "/";
}

function createRuntimeAdapter(
  ctx: NotificationRuntimeContext,
  bridge: DesktopBridge,
): NotificationRuntimeAdapter {
  return {
    notificationsEnabled: ctx.notificationsEnabled,
    preferences: ctx.preferences,
    workspaceId: ctx.workspaceId,
    workspaceSlug: ctx.workspaceSlug,
    currentUserId: ctx.currentUserId,
    currentUserName: ctx.currentUserName,
    currentPathname: resolveActivePathname(ctx.currentPathname),
    isWindowUnfocused: () => {
      if (typeof document === "undefined" || typeof window === "undefined") {
        return null;
      }
      return document.visibilityState === "hidden" || !document.hasFocus();
    },
    buildChatRoute: (workspaceSlug, chatId) => paths.chat(workspaceSlug, chatId),
    buildIssueRoute: (workspaceSlug, issueRef) => paths.issue(workspaceSlug, issueRef),
    fetchChatTitle: async (chatId) => {
      const detail = await ctx.queryClient.fetchQuery(
        chatQueryOptions(ctx.api, ctx.workspaceId, chatId, { limit: 1 }),
      );
      return detail.chat.title;
    },
    fetchIssueInfo: async (issueId) => {
      const issue = await ctx.queryClient.fetchQuery(
        issueQueryOptions(ctx.api, ctx.workspaceId, issueId),
      );
      return {
        identifier: issue.identifier,
        title: issue.title,
        assigneeType: issue.assignee?.type ?? null,
        assigneeId: issue.assignee?.id ?? null,
      };
    },
    getCachedIssueAssigneeId: (issueId, identifier) => {
      const cached =
        ctx.queryClient.getQueryData<IssueDetail>(workKeys.issue(ctx.workspaceId, issueId)) ??
        (identifier
          ? ctx.queryClient.getQueryData<IssueDetail>(workKeys.issue(ctx.workspaceId, identifier))
          : undefined);
      if (!cached) {
        return undefined;
      }
      return cached.assignee?.type === "member" ? cached.assignee.id : null;
    },
    fetchLatestReview: async (issueId) => {
      const reviewList = await ctx.api.listIssueReviews(issueId, { workspaceId: ctx.workspaceId, latestOnly: true });
      return reviewList.reviews[0] ?? null;
    },
    notify: (payload) => bridge.notify(payload),
    onInboxChanged: () => refreshInbox(ctx.queryClient, ctx.workspaceId),
    copy: notificationCopy,
  };
}

export function DesktopRealtime({ children }: { children: ReactNode }) {
  const bridge = useDesktopBridge();
  const desktopState = useDesktopState(bridge);
  const workspace = useWorkspace();
  const { me } = useAuth();
  const api = useApi();
  const queryClient = useQueryClient();
  const { push, pathname } = useNavigation();
  const { data: notificationPreferences } = useQuery(notificationPreferencesQueryOptions(api));
  const preferences = notificationPreferences ?? DEFAULT_NOTIFICATION_PREFERENCES;

  const trackerRef = useRef<NotificationTrackerState>(createNotificationTrackerState());
  const toggleSyncRef = useRef<NotificationToggleSyncState>({
    bridgeEnabled: null,
    serverEnabled: null,
  });
  const runtimeContextRef = useRef<NotificationRuntimeContext>({
    bridge,
    notificationsEnabled: desktopState?.notificationsEnabled ?? true,
    preferences,
    workspaceId: workspace.id,
    workspaceSlug: workspace.slug,
    currentUserId: me.user.id,
    currentUserName: me.user.name,
    currentPathname: pathname,
    api,
    queryClient,
  });

  useEffect(() => {
    runtimeContextRef.current = {
      bridge,
      notificationsEnabled: desktopState?.notificationsEnabled ?? true,
      preferences,
      workspaceId: workspace.id,
      workspaceSlug: workspace.slug,
      currentUserId: me.user.id,
      currentUserName: me.user.name,
      currentPathname: pathname,
      api,
      queryClient,
    };
  }, [
    api,
    bridge,
    desktopState?.notificationsEnabled,
    me.user.id,
    me.user.name,
    pathname,
    preferences,
    queryClient,
    workspace.id,
    workspace.slug,
  ]);

  useEffect(() => {
    trackerRef.current.seen.clear();
    trackerRef.current.issueSnapshots.clear();
  }, [workspace.id]);

  useEffect(() => {
    const current: NotificationToggleSyncState = {
      bridgeEnabled: desktopState?.notificationsEnabled ?? null,
      serverEnabled: notificationPreferences?.desktopEnabled ?? null,
    };
    const action = resolveNotificationToggleSync(toggleSyncRef.current, current);
    if (action.kind === "none") {
      toggleSyncRef.current = current;
      return;
    }
    toggleSyncRef.current = {
      bridgeEnabled: action.enabled,
      serverEnabled: action.enabled,
    };
    if (action.kind === "update_bridge" && bridge) {
      void bridge.updateConfig({ notificationsEnabled: action.enabled }).catch(() => undefined);
      return;
    }
    if (action.kind === "update_server") {
      void updateNotificationPreferences(api, { desktopEnabled: action.enabled })
        .then((updated) => {
          queryClient.setQueryData(notificationKeys.preferences, updated);
        })
        .catch(() => undefined);
    }
  }, [api, bridge, desktopState?.notificationsEnabled, notificationPreferences?.desktopEnabled, queryClient]);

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
        if (!ctx.bridge) {
          return;
        }
        const adapter = createRuntimeAdapter(ctx, ctx.bridge);
        void processRealtimeNotificationMessage(adapter, trackerRef.current, rawData);
      }
    };
  }, []);

  return (
    <RealtimeProvider getUrl={getRealtimeUrl} WebSocketImpl={WebSocketImpl}>
      {children}
    </RealtimeProvider>
  );
}
