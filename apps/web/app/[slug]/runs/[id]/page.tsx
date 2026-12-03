import { RunDetailPage } from "@baton/views/runs/run-detail-page";
import { t } from "@baton/views/i18n";
import type { Metadata } from "next";

export const metadata: Metadata = { title: t("runDetail") };

export default async function Run({ params }: { params: Promise<{ slug: string; id: string }> }) {
  const { slug, id } = await params;
  return <RunDetailPage slug={slug} id={id} />;
}
