import { MessageDraftPage } from "@baton/views/issues/message-draft-page";
import { PageTitle } from "../../../../platform/page-title";

export default async function Draft({ params }: { params: Promise<{ id: string }> }) {
  const { id } = await params;
  return <><PageTitle message="messageDraftInbox" /><MessageDraftPage id={id} /></>;
}
