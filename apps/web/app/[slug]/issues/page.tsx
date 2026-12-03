import { IssuesPage } from "@baton/views/issues/issues-page";
import { t } from "@baton/views/i18n";
import type { Metadata } from "next";

export const metadata: Metadata = { title: t("issues") };

export default function Issues() {
  return <IssuesPage />;
}
