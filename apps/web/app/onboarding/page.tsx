import { PageTitle } from "../../platform/page-title";
import { AuthGuard } from "@baton/views/shared/auth-guard";
import { OnboardingPage } from "@baton/views/onboarding/onboarding-page";

export default function Onboarding() {
  return <><PageTitle message="workspaceSetup" /><AuthGuard><OnboardingPage /></AuthGuard></>;
}
