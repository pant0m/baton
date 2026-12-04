import { PageTitle } from "../../../../platform/page-title";

// Settings open as a dialog owned by the workspace shell, which reads the section from this URL.
// The route only keeps settings links addressable; the page supplies the tab title.
export default function Settings() {
  return <PageTitle message="settings" />;
}
