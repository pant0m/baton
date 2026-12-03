import { ChatsPage } from "@baton/views/chats/chats-page";
import { t } from "@baton/views/i18n";
import type { Metadata } from "next";

export const metadata: Metadata = { title: t("chatsTitle") };

export default function Chats() {
  return <ChatsPage />;
}
