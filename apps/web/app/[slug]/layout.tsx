import { AppShell, AuthGuard, WorkspaceGuard } from "@baton/views";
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
