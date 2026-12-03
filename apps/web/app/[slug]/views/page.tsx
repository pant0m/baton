import { ViewsDirectoryPage } from "@baton/views/issues/views-directory-page";
import { t } from "@baton/views/i18n";
import type { Metadata } from "next";

export const metadata: Metadata = { title: t("viewsDirectoryTitle") };

export default function Views() {
  return <ViewsDirectoryPage />;
}
