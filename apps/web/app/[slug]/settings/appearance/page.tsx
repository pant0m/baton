import { AppearancePage } from "@baton/views";
import { t } from "@baton/views/i18n";
import type { Metadata } from "next";

export const metadata: Metadata = { title: t("appearance") };

export default function Appearance() {
  return <AppearancePage />;
}
