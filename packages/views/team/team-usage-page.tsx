"use client";

import { useLanguage } from "../i18n";
import { UsagePage } from "../settings/usage-page";
import { TeamShell } from "../shared/team-shell";

export function TeamUsagePage() {
  useLanguage();
  return (
    <TeamShell activeSection="usage">
      <UsagePage />
    </TeamShell>
  );
}
