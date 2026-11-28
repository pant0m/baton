import { MyIssuesPage } from "@baton/views";
import { t } from "@baton/views/i18n";
import type { Metadata } from "next";

export const metadata: Metadata = { title: t("myIssues") };

export default function MyIssues() {
  return <MyIssuesPage />;
}
