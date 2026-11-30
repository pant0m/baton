"use client";

import { MembersSettingsPage } from "../settings/members-settings-page";
import { TeamShell } from "../shared/team-shell";

export function TeamMembersPage() {
  return (
    <TeamShell activeSection="members">
      <MembersSettingsPage />
    </TeamShell>
  );
}
