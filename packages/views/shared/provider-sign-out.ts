import type { LogoutResult } from "@baton/core";
import type { DesktopBridge } from "../platform/desktop-bridge";

/**
 * The identity provider's sign-out URL to visit after signing out of Baton,
 * so the person does not come straight back without a password. The desktop
 * app signs in by email only and stays local.
 */
export function providerSignOutUrl(result: LogoutResult | undefined, bridge: DesktopBridge | null): string | null {
  if (bridge || !result?.endSessionUrl) return null;
  try {
    const url = new URL(result.endSessionUrl);
    return url.protocol === "https:" || url.protocol === "http:" ? url.href : null;
  } catch {
    return null;
  }
}
