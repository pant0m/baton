import { SquadDetailPage } from "@baton/views";
import { tSquads } from "@baton/views/i18n";
import type { Metadata } from "next";

export const metadata: Metadata = { title: tSquads("squads") };

export default async function Squad({ params }: { params: Promise<{ id: string }> }) {
  const { id } = await params;
  return <SquadDetailPage id={id} />;
}
