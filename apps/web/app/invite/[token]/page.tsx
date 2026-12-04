import { PageTitle } from "../../../platform/page-title";
import { InviteAcceptPage } from "@baton/views/auth/invite-accept-page";

export default async function InvitePage({ params }: { params: Promise<{ token: string }> }) {
  const { token } = await params;
  return <><PageTitle message="invitePageTitle" /><InviteAcceptPage token={decodeURIComponent(token)} /></>;
}
