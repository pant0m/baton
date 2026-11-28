import { SquadsPage } from "@baton/views";
import { t } from "@baton/views/i18n";
import type { Metadata } from "next";

export const metadata: Metadata = { title: t("squads") };

export default function Squads() {
  return <SquadsPage />;
}
