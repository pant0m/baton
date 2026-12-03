import { AuthGuard } from "@baton/views/shared/auth-guard";
import { OnboardingPage } from "@baton/views/onboarding/onboarding-page";
import { t } from "@baton/views/i18n";
import type { Metadata } from "next";

export const metadata: Metadata = { title: t("workspaceSetup") };

export default function Onboarding() {
  return <AuthGuard><OnboardingPage /></AuthGuard>;
}
