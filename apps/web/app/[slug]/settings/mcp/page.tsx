import { MCPSettingsPage } from "@baton/views";
import { t } from "@baton/views/i18n";
import type { Metadata } from "next";

export const metadata: Metadata = { title: t("mcpSettings") };

export default function MCPSettings() {
  return <MCPSettingsPage />;
}
