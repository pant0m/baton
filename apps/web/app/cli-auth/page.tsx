import { AuthGuard, CliAuthPage } from "@baton/views";
import { t } from "@baton/views/i18n";
import type { Metadata } from "next";

export const metadata: Metadata = { title: t("cliTitle") };

export default function CliAuth() {
  return <AuthGuard><CliAuthPage /></AuthGuard>;
}
