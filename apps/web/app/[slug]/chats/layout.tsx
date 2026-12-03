import { ChatsWorkbench } from "@baton/views/chats/chats-page";
import type { ReactNode } from "react";

export default function ChatsLayout({ children }: { children: ReactNode }) {
  return <ChatsWorkbench>{children}</ChatsWorkbench>;
}
