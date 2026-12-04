import { PageTitle } from "../../platform/page-title";
import { AuthGuard } from "@baton/views/shared/auth-guard";
import { CliAuthPage } from "@baton/views/auth/cli-auth-page";

export default function CliAuth() {
  return <><PageTitle message="cliTitle" /><AuthGuard><CliAuthPage /></AuthGuard></>;
}
