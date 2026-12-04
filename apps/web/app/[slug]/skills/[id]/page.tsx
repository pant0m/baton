import { PageTitle } from "../../../../platform/page-title";
import { SkillDetailPage } from "@baton/views/skills/skill-detail-page";

export default async function Skill({ params }: { params: Promise<{ id: string }> }) {
  const { id } = await params;
  return <><PageTitle message="skills" /><SkillDetailPage id={id} /></>;
}
