import { t } from "@baton/views/i18n";
import type { Metadata } from "next";

export const metadata: Metadata = { title: t("settings") };

// Settings open as a dialog owned by the workspace shell, which reads the section from this URL.
// The route only keeps settings links addressable; the page itself has nothing to show underneath.
export default function Settings() {
  return null;
}
