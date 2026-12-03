import { DocsPage } from "@baton/views/docs/docs-route";
import { t } from "@baton/views/i18n";
import type { Metadata } from "next";

export const metadata: Metadata = { title: t("navDocs") };

export default function Docs() {
  return <DocsPage />;
}
