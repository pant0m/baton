"use client";

import {
  applyRealtimeEvents, authKeys, createRealtimeBatcher, createRealtimeSocket, resyncAfterReconnect,
  type RealtimeSocketOptions,
} from "@baton/core";
import { useQueryClient } from "@tanstack/react-query";
import { createContext, useContext, useEffect, useRef, useState, type ReactNode } from "react";
import { useWorkspace } from "../layout/workspace-guard";

export type RealtimeProviderProps = {
  getUrl: (workspaceId: string) => string;
  WebSocketImpl?: RealtimeSocketOptions["WebSocketImpl"];
  children: ReactNode;
};

const DisconnectedContext = createContext(false);
const firstConnectionTimeout = 10_000;
const disconnectionNoticeDelay = 2_000;
const sessionReconnectDelay = 5_000;

export function useRealtimeDisconnected() {
  return useContext(DisconnectedContext);
}

export function RealtimeProvider(props: RealtimeProviderProps) {
  const { id } = useWorkspace();
  return <WorkspaceConnection key={id} workspaceId={id} {...props} />;
}

function WorkspaceConnection({ workspaceId, getUrl, WebSocketImpl, children }: RealtimeProviderProps & {
  workspaceId: string;
}) {
  const client = useQueryClient();
  const [disconnected, setDisconnected] = useState(false);
  const transport = useRef({ getUrl, WebSocketImpl });

  useEffect(() => {
    transport.current = { getUrl, WebSocketImpl };
  }, [getUrl, WebSocketImpl]);

  useEffect(() => {
    let active = true;
    let hasOpened = false;
    let needsResync = false;
    const deadline = setTimeout(() => {
      needsResync = true;
      setDisconnected(true);
    }, firstConnectionTimeout);
    let notice: ReturnType<typeof setTimeout> | undefined;
    let retry: ReturnType<typeof setTimeout> | undefined;
    let socket: ReturnType<typeof createRealtimeSocket>;
    let disposeBatcher: (() => void) | undefined;
    const newBatcher = () => createRealtimeBatcher({ apply: events => applyRealtimeEvents(client, workspaceId, events) });

    async function recheckSession() {
      const earliestRetry = Date.now() + sessionReconnectDelay;
      await client.invalidateQueries({ queryKey: authKeys.me, exact: true });
      if (!active || client.getQueryState(authKeys.me)?.status !== "success") return;
      retry = setTimeout(() => {
        if (client.getQueryState(authKeys.me)?.status === "success") connect();
      }, Math.max(0, earliestRetry - Date.now()));
    }

    function connect() {
      let batcher = newBatcher();
      disposeBatcher = () => batcher.dispose();
      const { getUrl, WebSocketImpl } = transport.current;
      socket = createRealtimeSocket({
        url: getUrl(workspaceId),
        WebSocketImpl,
        onEvent: event => {
          if (active && event.workspace_id === workspaceId) batcher.push(event);
        },
        onStatus: status => {
          if (!active) return;
          if (status === "open" || status === "reconnected") {
            hasOpened = true;
            clearTimeout(deadline);
            clearTimeout(notice);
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
              notice = setTimeout(() => setDisconnected(true), disconnectionNoticeDelay);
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
      clearTimeout(deadline);
      clearTimeout(retry);
      clearTimeout(notice);
      disposeBatcher?.();
      socket.close();
    };
  }, [client, workspaceId]);

  return <DisconnectedContext.Provider value={disconnected}>{children}</DisconnectedContext.Provider>;
}
