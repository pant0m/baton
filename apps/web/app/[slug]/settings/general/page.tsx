import { GeneralSettingsPage } from "@baton/views";
import { t } from "@baton/views/i18n";
import type { Metadata } from "next";

export const metadata: Metadata = { title: t("settingsGeneral") };

export default function General() {
  return <GeneralSettingsPage />;
}
