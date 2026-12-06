import { PluginPageRoute } from "@baton/views/shared/plugin-page";

export default async function PluginPage({ params }: { params: Promise<{ pluginId: string; pageId: string }> }) {
  const { pluginId, pageId } = await params;
  // PluginPageRoute sets the document title from the page it renders.
  return <PluginPageRoute pluginId={pluginId} pageId={pageId} />;
}
