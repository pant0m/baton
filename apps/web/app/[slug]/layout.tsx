import { AppShell, AuthGuard, WorkspaceGuard } from "@baton/views";
import type { ReactNode } from "react";

export default async function WorkspaceLayout({ children, params }: {
  children: ReactNode;
  params: Promise<{ slug: string }>;
}) {
  const { slug } = await params;
  return <AuthGuard><WorkspaceGuard slug={slug}><AppShell>{children}</AppShell></WorkspaceGuard></AuthGuard>;
}
