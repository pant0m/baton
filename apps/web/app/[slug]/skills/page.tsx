import { SkillsPage } from "@baton/views/skills/skills-page";
import { t } from "@baton/views/i18n";
import type { Metadata } from "next";

export const metadata: Metadata = { title: t("skills") };

export default function Skills() {
  return <SkillsPage />;
}
