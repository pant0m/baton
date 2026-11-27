import { SquadsPage } from "@baton/views";
import { tSquads } from "@baton/views/i18n";
import type { Metadata } from "next";

export const metadata: Metadata = { title: tSquads("squads") };

export default function Squads() {
  return <SquadsPage />;
}
