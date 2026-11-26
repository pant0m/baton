"use client";

import {
  applyRealtimeEvent, authKeys, createRealtimeSocket, resyncAfterReconnect, type RealtimeSocketOptions,
} from "@baton/core";
import { useQueryClient } from "@tanstack/react-query";
import { createContext, useContext, useEffect, useState, type ReactNode } from "react";
import { useWorkspace } from "../layout/workspace-guard";

export type RealtimeProviderProps = {
  getUrl: (workspaceId: string) => string;
  WebSocketImpl?: RealtimeSocketOptions["WebSocketImpl"];
  children: ReactNode;
};

const DisconnectedContext = createContext(false);
const firstConnectionTimeout = 10_000;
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

  useEffect(() => {
    let active = true;
    let hasOpened = false;
    const deadline = setTimeout(() => setDisconnected(true), firstConnectionTimeout);
    let retry: ReturnType<typeof setTimeout> | undefined;
    let socket: ReturnType<typeof createRealtimeSocket>;

    async function recheckSession() {
      const earliestRetry = Date.now() + sessionReconnectDelay;
      await client.invalidateQueries({ queryKey: authKeys.me, exact: true });
      if (!active || client.getQueryState(authKeys.me)?.status !== "success") return;
      retry = setTimeout(() => {
        if (client.getQueryState(authKeys.me)?.status === "success") connect();
      }, Math.max(0, earliestRetry - Date.now()));
    }

    function connect() {
      socket = createRealtimeSocket({
        url: getUrl(workspaceId),
        WebSocketImpl,
        onEvent: event => {
          if (active) applyRealtimeEvent(client, workspaceId, event);
        },
        onStatus: status => {
          if (!active) return;
          if (status === "open" || status === "reconnected") {
            hasOpened = true;
            clearTimeout(deadline);
            setDisconnected(false);
            if (status === "reconnected") void resyncAfterReconnect(client, workspaceId);
          } else if ((status === "closed" || status === "unauthorized") && hasOpened) {
            setDisconnected(true);
          }
          if (status === "unauthorized") void recheckSession();
        },
      });
    }

    connect();
    return () => {
      active = false;
      clearTimeout(deadline);
      clearTimeout(retry);
      socket.close();
    };
  }, [client, getUrl, WebSocketImpl, workspaceId]);

  return <DisconnectedContext.Provider value={disconnected}>{children}</DisconnectedContext.Provider>;
}
