"use client";

import { Button, CloseIcon } from "@baton/ui";
import { t } from "../i18n";
import type { WorkPage } from "../platform/current-work-page";
import type { UnifiedMentionOption } from "../shared/unified-composer-popover";

export function pageMentionOption(page: WorkPage): UnifiedMentionOption {
  const name = page.name.replace(/[\r\n]+/gu, " ");
  return {
    type: page.type,
    id: page.id,
    name,
    secondary: page.identifier,
    insertLabel: page.identifier ? `${page.identifier} ${name}` : name,
  };
}

export function ChatPageContextChip({ label, attached, disabled, onToggle }: {
  label: string;
  attached: boolean;
  disabled: boolean;
  onToggle: () => void;
}) {
  return (
    <Button
      size="sm"
      variant={attached ? "secondary" : "ghost"}
      className="max-w-full justify-self-start"
      aria-label={attached ? t("chatRemoveCurrentPage") : undefined}
      aria-description={attached ? label : undefined}
      title={label}
      disabled={disabled}
      onClick={onToggle}
    >
      <span className="min-w-0 truncate">
        {attached ? label : t("chatAttachCurrentPage", { page: label })}
      </span>
      {attached && <CloseIcon />}
    </Button>
  );
}
