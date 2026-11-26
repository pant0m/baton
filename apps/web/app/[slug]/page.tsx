import { t } from "@baton/views/i18n";
import type { Metadata } from "next";

export const metadata: Metadata = { title: t("workspaceTitle") };

export default function WorkspaceHome() {
  return <p className="mx-auto max-w-5xl rounded-panel border border-divider bg-surface p-6 text-muted">{t("workspaceEmpty")}</p>;
}
