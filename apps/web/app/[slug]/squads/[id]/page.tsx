import { PageTitle } from "../../../../platform/page-title";
import { SquadDetailPage } from "@baton/views/squads/squad-detail-page";

export default async function Squad({ params }: { params: Promise<{ id: string }> }) {
  const { id } = await params;
  return <><PageTitle message="squads" /><SquadDetailPage id={id} /></>;
}
