import { SkillDetailPage } from "@baton/views/skills/skill-detail-page";
import { t } from "@baton/views/i18n";
import type { Metadata } from "next";

export const metadata: Metadata = { title: t("skills") };

export default async function Skill({ params }: { params: Promise<{ id: string }> }) {
  const { id } = await params;
  return <SkillDetailPage id={id} />;
}
