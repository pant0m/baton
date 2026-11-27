import { ChatsPage } from "@baton/views";
import { tChats } from "@baton/views/i18n";
import type { Metadata } from "next";

export const metadata: Metadata = { title: tChats("chatsTitle") };

export default function Chats() {
  return <ChatsPage />;
}
