import { buildThemeInitScript } from "@baton/core";
import { connection } from "next/server";
import type { ReactNode } from "react";
import { Providers } from "./providers";
import "./globals.css";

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
