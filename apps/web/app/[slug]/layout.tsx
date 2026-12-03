import { AppShell } from "@baton/views/layout/app-shell";
import { AuthGuard } from "@baton/views/shared/auth-guard";
import { WorkspaceGuard } from "@baton/views/platform/workspace-guard";
import type { ReactNode } from "react";
import { WebRealtime } from "../../platform/realtime";

export default async function WorkspaceLayout({ children, params }: {
  children: ReactNode;
  params: Promise<{ slug: string }>;
}) {
  const { slug } = await params;
  return <AuthGuard>
    <WorkspaceGuard slug={slug}>
      <WebRealtime><AppShell>{children}</AppShell></WebRealtime>
    </WorkspaceGuard>
  </AuthGuard>;
}
