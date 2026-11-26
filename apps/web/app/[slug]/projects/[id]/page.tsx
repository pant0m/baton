import { IssueBoard, ProjectPage } from "@baton/views";
import { t } from "@baton/views/i18n";
import type { Metadata } from "next";

export const metadata: Metadata = { title: t("projects") };

export default async function Project({ params }: { params: Promise<{ id: string }> }) {
  const { id } = await params;
  return <ProjectPage id={id} board={<IssueBoard projectId={id} />} />;
}
