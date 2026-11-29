export interface DesktopServerSnapshot {
  serverUrl: string;
}

export interface DesktopBridgeHandle {
  getState(): Promise<DesktopServerSnapshot>;
  subscribe(listener: (state: DesktopServerSnapshot) => void): () => void;
}

function isObjectRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null;
}

function isDesktopBridgeHandle(value: unknown): value is DesktopBridgeHandle {
  return (
    isObjectRecord(value) &&
    typeof value.getState === "function" &&
    typeof value.subscribe === "function"
  );
}

export function getWindowDesktopBridge(): DesktopBridgeHandle | null {
  if (typeof window === "undefined") return null;
  const candidate: unknown = Reflect.get(window, "batonDesktop");
  return isDesktopBridgeHandle(candidate) ? candidate : null;
}
