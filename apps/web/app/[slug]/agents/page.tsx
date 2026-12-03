import { AgentsPage } from "@baton/views/agents/agents-page";
import { t } from "@baton/views/i18n";
import type { Metadata } from "next";

export const metadata: Metadata = { title: t("agents") };

export default function Agents() {
  return <AgentsPage />;
}
