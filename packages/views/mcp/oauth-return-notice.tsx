import { Callout } from "@baton/ui";
import { t } from "../i18n";
import { useNavigation } from "../platform/navigation";

/** The OAuth callback returns here with `oauth=denied` or `oauth=failed` when no account was connected. */
export function OAuthReturnNotice() {
  const outcome = new URLSearchParams(useNavigation().search).get("oauth");
  if (outcome !== "denied" && outcome !== "failed") return null;
  return <Callout tone="warning" role="status">{t(outcome === "denied" ? "appOAuthDenied" : "appOAuthFailed")}</Callout>;
}
