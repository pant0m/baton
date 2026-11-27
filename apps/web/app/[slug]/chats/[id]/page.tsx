import { ChatDetailPage } from "@baton/views";
import { tChats } from "@baton/views/i18n";
import type { Metadata } from "next";

export const metadata: Metadata = { title: tChats("chatsTitle") };

export default async function Chat({ params }: { params: Promise<{ id: string }> }) {
  const { id } = await params;
  return <ChatDetailPage id={id} />;
}
