import { LoginPage } from "@baton/views/auth/login-page";
import { t } from "@baton/views/i18n";
import type { Metadata } from "next";

export const metadata: Metadata = { title: t("login") };

export default function Login() {
  return <LoginPage />;
}
