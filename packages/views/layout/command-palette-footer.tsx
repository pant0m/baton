import { t } from "../i18n";
import { formatModShortcut } from "../shared/platform-shortcut";

function Keycap({ children }: { children: string }) {
  return (
    <kbd className="inline-flex min-w-4 items-center justify-center rounded border border-divider bg-surface px-1 py-0.5 font-mono text-[10px] leading-none text-muted">
      {children}
    </kbd>
  );
}

export function CommandPaletteFooter({
  inSubpage,
  searching,
  hasCommands,
  canOpenInNewTab,
}: {
  inSubpage: boolean;
  searching: boolean;
  hasCommands: boolean;
  canOpenInNewTab: boolean;
}) {
  return (
    <div className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-t border-divider bg-surface-subtle/50 px-3.5 py-2 text-[11.5px] text-muted">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
        <span>{t("commandHint")}</span>
        {inSubpage ? (
          <span className="inline-flex items-center gap-1">
            <Keycap>⌫</Keycap>
            <span>{t("commandFooterBack")}</span>
          </span>
        ) : (
          <span className="hidden items-center gap-2 sm:inline-flex">
            {canOpenInNewTab && (
              <span className="inline-flex items-center gap-1">
                <Keycap>{formatModShortcut("↵")}</Keycap>
                <span>{t("commandFooterNewTab")}</span>
              </span>
            )}
            <span className="inline-flex items-center gap-1">
              <Keycap>&gt;</Keycap>
              <span>{t("commandFooterCommands")}</span>
            </span>
            <span className="inline-flex items-center gap-1">
              <Keycap>#</Keycap>
              <span>{t("commandFooterIssues")}</span>
            </span>
            <span className="inline-flex items-center gap-1">
              <Keycap>@</Keycap>
              <span>{t("commandFooterPeople")}</span>
            </span>
          </span>
        )}
      </div>
      {searching && hasCommands && (
        <span role="status">{t("commandSearching")}</span>
      )}
    </div>
  );
}
