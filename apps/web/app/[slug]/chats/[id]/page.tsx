import { ChatDetailPage } from "@baton/views/chats/chat-detail-page";
import { t } from "@baton/views/i18n";
import type { Metadata } from "next";

export const metadata: Metadata = { title: t("chatsTitle") };

export default async function Chat({ params }: { params: Promise<{ id: string }> }) {
  const { id } = await params;
  return <ChatDetailPage id={id} />;
}
