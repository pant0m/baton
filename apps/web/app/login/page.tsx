import { LoginPage } from "@baton/views";
import { t } from "@baton/views/i18n";
import type { Metadata } from "next";

export const metadata: Metadata = { title: t("login") };

export default function Login() {
  return <LoginPage />;
}
