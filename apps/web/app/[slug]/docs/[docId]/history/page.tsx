import { PageTitle } from "../../../../../platform/page-title";
import { DocHistoryPage } from "@baton/views/docs/doc-history-route";

export default async function DocHistory({ params }: { params: Promise<{ docId: string }> }) {
  const { docId } = await params;
  return <><PageTitle message="docHistoryPageTitle" /><DocHistoryPage docId={docId} /></>;
}
