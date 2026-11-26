import { ProjectsPage } from "@baton/views";
import { t } from "@baton/views/i18n";
import type { Metadata } from "next";

export const metadata: Metadata = { title: t("projects") };

export default function Projects() {
  return <ProjectsPage />;
}
