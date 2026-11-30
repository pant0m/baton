"use client";

import { UsagePage } from "../settings/usage-page";
import { TeamShell } from "../shared/team-shell";

export function TeamUsagePage() {
  return (
    <TeamShell activeSection="usage">
      <UsagePage />
    </TeamShell>
  );
}
