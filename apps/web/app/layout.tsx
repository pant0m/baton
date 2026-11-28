import { buildThemeInitScript } from "@baton/core";
import { t } from "@baton/views/i18n";
import type { Metadata } from "next";
import { connection } from "next/server";
import type { ReactNode } from "react";
import { Providers } from "./providers";
import "./globals.css";

export const metadata: Metadata = {
  title: { default: t("appName"), template: `%s | ${t("appName")}` },
};

const themeInitScript = buildThemeInitScript();

export default async function Layout({ children }: { children: ReactNode }) {
  await connection();

  return (
    <html lang="zh-CN" suppressHydrationWarning>
      <head>
        <script dangerouslySetInnerHTML={{ __html: themeInitScript }} />
      </head>
      <body><Providers>{children}</Providers></body>
    </html>
  );
}
