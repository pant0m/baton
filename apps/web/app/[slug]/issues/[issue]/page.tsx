import { PageTitle } from "../../../../platform/page-title";
import { IssuePage } from "@baton/views/issues/issue-page";

export default async function Issue({ params }: { params: Promise<{ issue: string }> }) {
  const { issue } = await params;
  return <><PageTitle message="issues" /><IssuePage issue={issue} /></>;
}
