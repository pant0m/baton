import { PageTitle } from "../../../../platform/page-title";
import { AgentDetailPage } from "@baton/views/agents/agent-detail-page";

export default async function Agent({ params }: { params: Promise<{ id: string }> }) {
  const { id } = await params;
  return <><PageTitle message="agents" /><AgentDetailPage id={id} /></>;
}
