import { SquadDetailPage } from "@baton/views/squads/squad-detail-page";
import { t } from "@baton/views/i18n";
import type { Metadata } from "next";

export const metadata: Metadata = { title: t("squads") };

export default async function Squad({ params }: { params: Promise<{ id: string }> }) {
  const { id } = await params;
  return <SquadDetailPage id={id} />;
}
