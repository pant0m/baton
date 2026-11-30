import { InboxPage } from "@baton/views";
import { t } from "@baton/views/i18n";
import type { Metadata } from "next";

export const metadata: Metadata = { title: t("inboxTitle") };

export default function Inbox() {
  return <InboxPage />;
}
