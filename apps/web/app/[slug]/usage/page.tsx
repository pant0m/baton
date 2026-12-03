import { TeamUsagePage } from "@baton/views/team/team-usage-page";
import { t } from "@baton/views/i18n";
import type { Metadata } from "next";

export const metadata: Metadata = { title: t("usage") };

export default function Usage() {
  return <TeamUsagePage />;
}
