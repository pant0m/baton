import { PluginPageRoute } from "@baton/views/shared/plugin-page";
import { PageTitle } from "../../../../../platform/page-title";

export default async function PluginPage({ params }: { params: Promise<{ pluginId: string; pageId: string }> }) {
  const { pluginId, pageId } = await params;
  return <><PageTitle message="pluginExtensions" /><PluginPageRoute pluginId={pluginId} pageId={pageId} /></>;
}
