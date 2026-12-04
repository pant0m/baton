import { PageTitle } from "../../../../platform/page-title";
import { DocsPage } from "@baton/views/docs/docs-route";

export default async function DocDetail({ params }: { params: Promise<{ docId: string }> }) {
  const { docId } = await params;
  return <><PageTitle message="navDocs" /><DocsPage selectedDocId={docId} /></>;
}
