import type { LogoutResult } from "@baton/core";
import type { DesktopBridge } from "../platform/desktop-bridge";

/**
 * The identity provider's sign-out URL to visit after signing out of Baton,
 * so the person does not come straight back without a password. The desktop
 * app signs in by email only and stays local.
 */
export function providerSignOutUrl(
  result: LogoutResult | undefined,
  bridge: DesktopBridge | null,
  returnTo?: string,
): string | null {
  if (bridge || !result?.endSessionUrl) return null;
  try {
    const url = new URL(result.endSessionUrl);
    if (url.protocol !== "https:" && url.protocol !== "http:") return null;
    // The provider passes `state` back to the sign-in page, which treats it as the destination.
    if (returnTo) url.searchParams.set("state", returnTo);
    return url.href;
  } catch {
    return null;
  }
}
