"use client";

import { Button, SpeechIcon } from "@baton/ui";
import { t } from "../i18n";
import { useQuickChat } from "../platform/quick-chat";

import { useWorkspaceAgents } from "./actor-options";

/** Secondary empty-state CTA that opens the Chief of Staff quick chat with a prefilled prompt. */
export function ChiefEmptyAction({ prompt }: { prompt: string }) {
  const quickChat = useQuickChat();
  const agents = useWorkspaceAgents(Boolean(quickChat));
  const chief = agents.data?.agents.find(agent => agent.isChiefOfStaff && !agent.archivedAt);
  if (!quickChat) return null;
  return (
    <Button
      variant="secondary"
      onClick={() => quickChat.openDrawer({ chief: true, prefill: prompt })}
    >
      <SpeechIcon />
      {t("emptyAskChiefCreate", { name: chief?.name.trim() || t("chiefDefaultName") })}
    </Button>
  );
}
