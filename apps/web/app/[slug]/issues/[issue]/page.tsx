import { IssuePage } from "@baton/views/issues/issue-page";
import { t } from "@baton/views/i18n";
import type { Metadata } from "next";

export const metadata: Metadata = { title: t("issues") };

export default async function Issue({ params }: { params: Promise<{ issue: string }> }) {
  const { issue } = await params;
  return <IssuePage issue={issue} />;
}
