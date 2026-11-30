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

export interface DesktopConfigPatch {
  serverUrl?: string;
  daemonEnabled?: boolean;
  machineName?: string;
  browseRoot?: string;
  maxConcurrency?: number;
  autoUpdateApp?: boolean;
  launchAtLogin?: boolean;
}

export interface DesktopConfig {
  serverUrl: string;
  daemonEnabled: boolean;
  machineName: string;
  browseRoot: string;
  maxConcurrency: number;
  autoUpdateApp: boolean;
  launchAtLogin: boolean;
}

export interface DesktopState {
  platform: "darwin" | "win32" | "linux";
  arch: string;
  serverUrl: string;
  autoUpdateApp: boolean;
  launchAtLogin: boolean;
  update: DesktopUpdateState;
  daemon: DesktopDaemonState;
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
}

export interface BridgeAuthContext {
  sessionCookie: string | null;
  csrfCookie: string | null;
  workspaceId: string | null;
}
