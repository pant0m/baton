import { THEME_STORAGE_KEY } from "@baton/core";
import { t } from "@baton/views/i18n";
import type { Metadata } from "next";
import { connection } from "next/server";
import type { ReactNode } from "react";
import { Providers } from "./providers";
import "./globals.css";

export const metadata: Metadata = {
  title: { default: t("appName"), template: `%s | ${t("appName")}` },
};

// Runs before first paint so an explicit light or dark choice never flashes the other palette.
const themeInitScript = `try{var r=localStorage.getItem(${JSON.stringify(THEME_STORAGE_KEY)});var p=r&&JSON.parse(r);var t=p&&p.state&&p.state.theme;if(t==="light"||t==="dark")document.documentElement.dataset.theme=t}catch(e){}`;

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
