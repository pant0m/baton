"use client";

import {
  applyRealtimeEvent, createRealtimeSocket, resyncAfterReconnect, type RealtimeSocketOptions,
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
    const socket = createRealtimeSocket({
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
        } else if (status === "closed" && hasOpened) {
          setDisconnected(true);
        }
      },
    });
    return () => {
      active = false;
      clearTimeout(deadline);
      socket.close();
    };
  }, [client, getUrl, WebSocketImpl, workspaceId]);

  return <DisconnectedContext.Provider value={disconnected}>{children}</DisconnectedContext.Provider>;
}
