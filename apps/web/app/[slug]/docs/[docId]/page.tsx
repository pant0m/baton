import { DocsPage } from "@baton/views/docs/docs-route";
import { t } from "@baton/views/i18n";
import type { Metadata } from "next";

export const metadata: Metadata = { title: t("navDocs") };

export default async function DocDetail({ params }: { params: Promise<{ docId: string }> }) {
  const { docId } = await params;
  return <DocsPage selectedDocId={docId} />;
}
