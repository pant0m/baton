import { Callout } from "@baton/ui";
import { t } from "../i18n";
import { useNavigation } from "../platform/navigation";

const notices = {
  connected: { tone: "success", text: "appOAuthConnected" },
  denied: { tone: "warning", text: "appOAuthDenied" },
  failed: { tone: "warning", text: "appOAuthFailed" },
} as const;

/** The OAuth callback returns here with `oauth=connected`, `oauth=denied` or `oauth=failed`. */
export function OAuthReturnNotice() {
  const outcome = new URLSearchParams(useNavigation().search).get("oauth");
  if (outcome !== "connected" && outcome !== "denied" && outcome !== "failed") return null;
  const notice = notices[outcome];
  return <Callout tone={notice.tone} role="status">{t(notice.text)}</Callout>;
}
