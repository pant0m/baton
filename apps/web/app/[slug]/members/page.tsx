import { TeamMembersPage } from "@baton/views/team/team-members-page";
import { t } from "@baton/views/i18n";
import type { Metadata } from "next";

export const metadata: Metadata = { title: t("settingsNavMembers") };

export default function Members() {
  return <TeamMembersPage />;
}
