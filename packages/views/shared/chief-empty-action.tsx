"use client";

import { Button, SpeechIcon } from "@baton/ui";
import { t } from "../i18n";
import { useQuickChat } from "../platform/quick-chat";

/** Secondary empty-state CTA that opens the Chief of Staff quick chat with a prefilled prompt. */
export function ChiefEmptyAction({ prompt }: { prompt: string }) {
  const quickChat = useQuickChat();
  if (!quickChat) return null;
  return (
    <Button
      variant="secondary"
      onClick={() => quickChat.openDrawer({ chief: true, prefill: prompt })}
    >
      <SpeechIcon />
      {t("emptyAskChiefCreate")}
    </Button>
  );
}
