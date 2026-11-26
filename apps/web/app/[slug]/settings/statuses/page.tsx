import { StatusesPage } from "@baton/views";
import { t } from "@baton/views/i18n";
import type { Metadata } from "next";

export const metadata: Metadata = { title: t("statuses") };

export default function Statuses() {
  return <StatusesPage />;
}
