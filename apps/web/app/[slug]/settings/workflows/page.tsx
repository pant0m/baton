import { WorkflowsPage } from "@baton/views";
import { t } from "@baton/views/i18n";
import type { Metadata } from "next";

export const metadata: Metadata = { title: t("workflows") };

export default function Workflows() {
  return <WorkflowsPage />;
}
