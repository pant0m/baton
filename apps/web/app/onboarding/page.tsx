import { PageTitle } from "../../platform/page-title";
import { AuthGuard } from "@baton/views/shared/auth-guard";
import { OnboardingPage } from "@baton/views/onboarding/onboarding-page";
import { WebPersonalRealtime } from "../../platform/realtime";

export default function Onboarding() {
  return <><PageTitle message="workspaceSetup" /><AuthGuard><WebPersonalRealtime><OnboardingPage /></WebPersonalRealtime></AuthGuard></>;
}
