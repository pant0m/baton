import { IssueBoard } from "@baton/views/issues/issues-page";
import { ProjectPage } from "@baton/views/projects/project-page";
import { t } from "@baton/views/i18n";
import type { Metadata } from "next";

export const metadata: Metadata = { title: t("projects") };

export default async function Project({ params }: { params: Promise<{ id: string }> }) {
  const { id } = await params;
  return <ProjectPage id={id} board={<IssueBoard projectId={id} />} />;
}
