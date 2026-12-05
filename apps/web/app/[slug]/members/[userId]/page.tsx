import { MemberDetailPage } from "@baton/views/team/member-detail-page";
import { PageTitle } from "../../../../platform/page-title";

export default async function Member({ params }: { params: Promise<{ userId: string }> }) {
  const { userId } = await params;
  return <><PageTitle message="settingsNavMembers" /><MemberDetailPage userId={userId} /></>;
}
