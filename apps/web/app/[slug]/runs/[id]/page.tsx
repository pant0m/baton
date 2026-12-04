import { PageTitle } from "../../../../platform/page-title";
import { RunDetailPage } from "@baton/views/runs/run-detail-page";

export default async function Run({ params }: { params: Promise<{ slug: string; id: string }> }) {
  const { slug, id } = await params;
  return <><PageTitle message="runDetail" /><RunDetailPage slug={slug} id={id} /></>;
}
