import { PageTitle } from "../../../../platform/page-title";
import { ChatDetailPage } from "@baton/views/chats/chat-detail-page";

export default async function Chat({ params }: { params: Promise<{ id: string }> }) {
  const { id } = await params;
  return <><PageTitle message="chatsTitle" /><ChatDetailPage id={id} /></>;
}
