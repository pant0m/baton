import { DocsPage } from "@baton/views";
import { t } from "@baton/views/i18n";
import type { Metadata } from "next";

export const metadata: Metadata = { title: t("navDocs") };

export default function Docs() {
  return <DocsPage />;
}
