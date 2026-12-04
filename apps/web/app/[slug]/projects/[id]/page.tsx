import { PageTitle } from "../../../../platform/page-title";
import { IssueBoard } from "@baton/views/issues/issues-page";
import { ProjectPage } from "@baton/views/projects/project-page";

export default async function Project({ params }: { params: Promise<{ id: string }> }) {
  const { id } = await params;
  return <><PageTitle message="projects" /><ProjectPage id={id} board={<IssueBoard projectId={id} />} /></>;
}
