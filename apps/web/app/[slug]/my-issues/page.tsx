import { MyIssuesPage } from "@baton/views/issues/my-issues-page";
import { t } from "@baton/views/i18n";
import type { Metadata } from "next";

export const metadata: Metadata = { title: t("myIssues") };

export default function MyIssues() {
  return <MyIssuesPage />;
}
