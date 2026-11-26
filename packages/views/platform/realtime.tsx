"use client";

import {
  ApiError, applyRealtimeEvents, createRealtimeBatcher, createRealtimeSocket, meQueryOptions, resyncAfterReconnect,
  type RealtimeSocketOptions, type RealtimeTimers,
} from "@baton/core";
import { isCancelledError, useQueryClient } from "@tanstack/react-query";
import { createContext, useContext, useEffect, useRef, useState, type ReactNode } from "react";
import { useApi } from "./api-context";
import { useWorkspace } from "../layout/workspace-guard";

export type RealtimeProviderProps = {
  getUrl: (workspaceId: string) => string;
  WebSocketImpl?: RealtimeSocketOptions["WebSocketImpl"];
  timers?: RealtimeTimers;
  children: ReactNode;
};

const DisconnectedContext = createContext(false);
const firstConnectionTimeout = 10_000;
const disconnectionNoticeDelay = 2_000;
const sessionReconnectDelay = 5_000;
const maxSessionReconnectDelay = 30_000;

export function useRealtimeDisconnected() {
  return useContext(DisconnectedContext);
}

export function RealtimeProvider(props: RealtimeProviderProps) {
  const { id } = useWorkspace();
  return <WorkspaceConnection key={id} workspaceId={id} {...props} />;
}

function WorkspaceConnection({ workspaceId, getUrl, WebSocketImpl, timers = globalThis, children }: RealtimeProviderProps & {
  workspaceId: string;
}) {
  const client = useQueryClient();
  const api = useApi();
  const [disconnected, setDisconnected] = useState(false);
  const transport = useRef({ getUrl, WebSocketImpl });

  useEffect(() => {
    transport.current = { getUrl, WebSocketImpl };
  }, [getUrl, WebSocketImpl]);

  useEffect(() => {
    let active = true;
    let hasOpened = false;
    let needsResync = false;
    const deadline = timers.setTimeout(() => {
      needsResync = true;
      setDisconnected(true);
    }, firstConnectionTimeout);
    let notice: ReturnType<typeof setTimeout> | undefined;
    let retry: ReturnType<typeof setTimeout> | undefined;
    let lastReplacement = -Infinity;
    let socket: ReturnType<typeof createRealtimeSocket>;
    let disposeBatcher: (() => void) | undefined;
    const newBatcher = () => createRealtimeBatcher({ timers, apply: events => applyRealtimeEvents(client, workspaceId, events) });

    async function recheckSession(delay = sessionReconnectDelay) {
      try {
        await client.fetchQuery({ ...meQueryOptions(api), staleTime: 0, retry: false, networkMode: "always" });
      } catch (error) {
        if (active && !isCancelledError(error) && !(error instanceof ApiError && error.status === 401)) {
          retry = timers.setTimeout(() => {
            void recheckSession(Math.min(delay * 2, maxSessionReconnectDelay));
          }, delay);
        }
        return;
      }
      if (!active) return;

      const replaceSocket = () => {
        lastReplacement = Date.now();
        connect();
      };
      const remaining = lastReplacement + sessionReconnectDelay - Date.now();
      if (remaining > 0) retry = timers.setTimeout(replaceSocket, remaining);
      else replaceSocket();
    }

    function connect() {
      let batcher = newBatcher();
      disposeBatcher = () => batcher.dispose();
      const { getUrl, WebSocketImpl } = transport.current;
      socket = createRealtimeSocket({
        url: getUrl(workspaceId),
        WebSocketImpl,
        timers,
        onEvent: event => {
          if (active && event.workspace_id === workspaceId) batcher.push(event);
        },
        onStatus: status => {
          if (!active) return;
          if (status === "open" || status === "reconnected") {
            hasOpened = true;
            timers.clearTimeout(deadline);
            if (notice !== undefined) timers.clearTimeout(notice);
            notice = undefined;
            setDisconnected(false);
            if (needsResync || status === "reconnected") {
              batcher.dispose();
              batcher = newBatcher();
              void resyncAfterReconnect(client, workspaceId);
            }
            needsResync = false;
          } else if (status === "closed" || status === "unauthorized") {
            needsResync = true;
            if (hasOpened && notice === undefined) {
              notice = timers.setTimeout(() => setDisconnected(true), disconnectionNoticeDelay);
            }
          }
          if (status === "unauthorized") {
            batcher.dispose();
            void recheckSession();
          }
        },
      });
    }

    connect();
    return () => {
      active = false;
      timers.clearTimeout(deadline);
      if (retry !== undefined) timers.clearTimeout(retry);
      if (notice !== undefined) timers.clearTimeout(notice);
      disposeBatcher?.();
      socket.close();
    };
  }, [api, client, timers, workspaceId]);

  return <DisconnectedContext.Provider value={disconnected}>{children}</DisconnectedContext.Provider>;
}
