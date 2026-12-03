import { InviteAcceptPage } from "@baton/views/auth/invite-accept-page";
import { t } from "@baton/views/i18n";
import type { Metadata } from "next";

export const metadata: Metadata = { title: t("invitePageTitle") };

export default async function InvitePage({ params }: { params: Promise<{ token: string }> }) {
  const { token } = await params;
  return <InviteAcceptPage token={decodeURIComponent(token)} />;
}
