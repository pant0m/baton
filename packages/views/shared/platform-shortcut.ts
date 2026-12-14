import { useEffect, useState } from "react";

export function isApplePlatform(): boolean {
  if (typeof navigator === "undefined") return true;
  const nav = navigator as Navigator & { userAgentData?: { platform?: string } };
  const platform = nav.userAgentData?.platform || nav.platform || nav.userAgent || "";
  return /Mac|iPhone|iPad|iPod/iu.test(platform);
}

/**
 * SSR-hydration-safe platform flag: starts `true` so server HTML and initial client render match,
 * then updates on mount for Windows/Linux clients.
 */
export function useIsApplePlatform(): boolean {
  const [apple, setApple] = useState(true);
  useEffect(() => {
    setApple(isApplePlatform());
  }, []);
  return apple;
}

export function modKeyLabel(apple = isApplePlatform()): string {
  return apple ? "⌘" : "Ctrl";
}

export function formatModShortcut(key: string, apple = isApplePlatform()): string {
  return apple ? `⌘${key}` : `Ctrl+${key}`;
}
