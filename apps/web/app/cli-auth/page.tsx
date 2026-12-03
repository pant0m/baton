import { AuthGuard } from "@baton/views/shared/auth-guard";
import { CliAuthPage } from "@baton/views/auth/cli-auth-page";
import { t } from "@baton/views/i18n";
import type { Metadata } from "next";

export const metadata: Metadata = { title: t("cliTitle") };

export default function CliAuth() {
  return <AuthGuard><CliAuthPage /></AuthGuard>;
}
