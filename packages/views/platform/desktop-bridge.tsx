"use client";

import { createContext, useContext, useEffect, useState, type ReactNode } from "react";

export type DesktopUpdateStatus =
  | "idle"
  | "checking"
  | "available"
  | "not_available"
  | "downloading"
  | "downloaded"
  | "error"
  | "dev_mode";

export interface DesktopUpdateState {
  status: DesktopUpdateStatus;
  currentVersion: string;
  latestVersion: string | null;
  downloadPercent: number | null;
  checkedAt: string | null;
  error: string | null;
  manualDownloadRequired?: boolean;
  releaseUrl?: string | null;
}

export type DesktopDaemonStatus =
  | "stopped"
  | "waiting_auth"
  | "starting"
  | "running"
  | "error";

export interface DesktopDaemonState {
  enabled: boolean;
  status: DesktopDaemonStatus;
  pid: number | null;
  machineName: string;
  browseRoot: string;
  maxConcurrency: number;
  workspaceId: string | null;
  binaryPath: string | null;
  error: string | null;
  logs: readonly string[];
}

export interface DesktopPreferences {
  autoUpdateApp: boolean;
  launchAtLogin: boolean;
  notificationsEnabled: boolean;
}

export interface DesktopConfigPatch {
  serverUrl?: string;
  daemonEnabled?: boolean;
  machineName?: string;
  browseRoot?: string;
  maxConcurrency?: number;
  autoUpdateApp?: boolean;
  launchAtLogin?: boolean;
  notificationsEnabled?: boolean;
}

export interface DesktopState extends DesktopPreferences {
  platform: "darwin" | "win32" | "linux";
  arch: string;
  serverUrl: string;
  update: DesktopUpdateState;
  daemon: DesktopDaemonState;
}

export interface DesktopNotifyInput {
  title: string;
  body: string;
  route?: string;
  force?: boolean;
}

export interface DesktopBridge {
  getState(): Promise<DesktopState>;
  subscribe(listener: (state: DesktopState) => void): () => void;
  updateConfig(patch: DesktopConfigPatch): Promise<DesktopState>;
  pickDirectory(): Promise<string | null>;
  openPath(targetPath: string): Promise<void>;
  restartDaemon(): Promise<DesktopState>;
  checkForUpdates(): Promise<DesktopState>;
  downloadUpdate(): Promise<DesktopState>;
  quitAndInstallUpdate(): Promise<void>;
  notify(input: DesktopNotifyInput): Promise<boolean>;
  onNavigate?(listener: (route: string) => void): () => void;
}

export type DesktopBridgeAPI = DesktopBridge;

declare global {
  interface Window {
    batonDesktop?: DesktopBridge;
  }
}

const DesktopBridgeContext = createContext<DesktopBridge | null | undefined>(undefined);

export function DesktopBridgeProvider({
  bridge,
  children,
}: {
  bridge: DesktopBridge | null;
  children: ReactNode;
}) {
  return <DesktopBridgeContext.Provider value={bridge}>{children}</DesktopBridgeContext.Provider>;
}

export function useDesktopBridge(): DesktopBridge | null {
  const provided = useContext(DesktopBridgeContext);
  if (provided !== undefined) return provided;
  if (typeof window !== "undefined" && window.batonDesktop) {
    return window.batonDesktop;
  }
  return null;
}

export function useDesktopState(bridge: DesktopBridge | null): DesktopState | null {
  const [state, setState] = useState<DesktopState | null>(null);
  const [trackedBridge, setTrackedBridge] = useState<DesktopBridge | null>(bridge);
  if (bridge !== trackedBridge) {
    setTrackedBridge(bridge);
    setState(null);
  }

  useEffect(() => {
    if (!bridge) return;
    let active = true;
    void bridge.getState().then((initial) => {
      if (active) setState(initial);
    });
    const unsubscribe = bridge.subscribe((next) => {
      if (active) setState(next);
    });
    return () => {
      active = false;
      unsubscribe();
    };
  }, [bridge]);

  return state;
}

export function usePublicServerUrl(): string {
  const bridge = useDesktopBridge();
  const desktop = useDesktopState(bridge);
  if (bridge) return desktop?.serverUrl.replace(/\/+$/u, "") ?? "";
  return typeof window === "undefined" ? "" : window.location.origin;
}
