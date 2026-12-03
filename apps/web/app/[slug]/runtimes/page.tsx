import { RuntimesPage } from "@baton/views/runtimes/runtimes-page";
import { t } from "@baton/views/i18n";
import type { Metadata } from "next";

export const metadata: Metadata = { title: t("runtimes") };

export default function Runtimes() {
  return <RuntimesPage />;
}
