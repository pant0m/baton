import { DocHistoryPage } from "@baton/views/docs/doc-history-route";
import { t } from "@baton/views/i18n";
import type { Metadata } from "next";

export const metadata: Metadata = { title: t("docHistoryPageTitle") };

export default async function DocHistory({ params }: { params: Promise<{ docId: string }> }) {
  const { docId } = await params;
  return <DocHistoryPage docId={docId} />;
}
