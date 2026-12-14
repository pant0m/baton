import type { IssueSection as Section } from "@baton/core";
import { Button, DisclosureChevron } from "@baton/ui";
import { Suspense, useId, useState, type ReactNode } from "react";
import { t } from "../i18n";
import { useWorkspace } from "../platform/workspace-guard";
import { useOptionalIssueView } from "../shared/issue-view-provider";

export function SidebarSection({
  title,
  count,
  countWhenOpen = false,
  status,
  actions,
  defaultOpen = true,
  open: controlledOpen,
  onOpenChange,
  borderTop = true,
  ariaLabel,
  dataTestId,
  children,
}: {
  title: string;
  count?: number;
  countWhenOpen?: boolean;
  status?: ReactNode;
  actions?: ReactNode;
  defaultOpen?: boolean;
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  borderTop?: boolean;
  ariaLabel?: string;
  dataTestId?: string;
  children: ReactNode;
}) {
  const headingId = useId();
  const panelId = useId();
  const [uncontrolledOpen, setUncontrolledOpen] = useState(defaultOpen);
  const open = controlledOpen ?? uncontrolledOpen;
  const setOpen = (next: boolean) => {
    if (controlledOpen === undefined) setUncontrolledOpen(next);
    onOpenChange?.(next);
  };
  const showCount = count !== undefined && count > 0 && (!open || countWhenOpen);

  return (
    <section
      aria-labelledby={ariaLabel ? undefined : headingId}
      aria-label={ariaLabel}
      data-testid={dataTestId}
      className={`grid min-w-0 gap-2 ${borderTop ? "border-t border-divider pt-3" : ""}`}
    >
      <div className="flex min-w-0 items-center gap-1.5">
        <h3 className="min-w-0 flex-1">
          <button
            type="button"
            aria-expanded={open}
            aria-controls={open ? panelId : undefined}
            onClick={() => setOpen(!open)}
            className="flex w-full min-w-0 cursor-pointer items-center gap-1.5 rounded-control px-1 py-0.5 text-start text-caption font-semibold text-muted transition-colors hover:bg-surface-subtle hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action"
          >
            <DisclosureChevron expanded={open} className="size-3" />
            <span id={headingId} className="truncate">{title}</span>
          </button>
        </h3>
        {showCount && (
          <span className="shrink-0 rounded-full bg-surface-subtle px-1.5 py-0.5 text-dense leading-none font-medium tabular-nums text-muted ring-1 ring-inset ring-divider">
            {count}
          </span>
        )}
        {status && <div className="shrink-0">{status}</div>}
        {actions && <div className="flex shrink-0 items-center gap-1">{actions}</div>}
      </div>
      {open && <div id={panelId} className="grid min-w-0 gap-2 transition-opacity duration-(--duration-micro) ease-(--ease-out-quart) starting:opacity-0 motion-reduce:transition-none">{children}</div>}
    </section>
  );
}

export function IssueDisclosure({ label, description, open, onToggle, summary, children }: {
  label: string; description?: string; open: boolean; onToggle: () => void; summary?: ReactNode; children: ReactNode;
}) {
  const panel = useId();
  return <div className="grid min-w-0 gap-1">
    <Button variant="ghost" size="sm" aria-label={label} aria-description={description} aria-expanded={open} aria-controls={open ? panel : undefined}
      className="min-w-0 justify-start gap-2 px-1.5 text-start" onClick={onToggle}>
      <DisclosureChevron expanded={open} />
      <span className="min-w-0 text-control wrap-anywhere">{label}</span>
      {summary && <span className="ms-auto">{summary}</span>}
    </Button>
    {open && <div id={panel} className="min-w-0 transition-opacity duration-(--duration-micro) ease-(--ease-out-quart) starting:opacity-0 motion-reduce:transition-none">
      <Suspense fallback={<p role="status" className="px-2 py-1 text-caption text-muted">{t("loading")}</p>}>
        {children}
      </Suspense>
    </div>}
  </div>;
}

export function RememberedIssueSection({ name, label, children }: { name: Section; label: string; children: ReactNode }) {
  const { id } = useWorkspace();
  const view = useOptionalIssueView(id);
  const [localOpen, setLocalOpen] = useState(false);
  const open = view?.expandedIssueSections.includes(name) ?? localOpen;
  return <IssueDisclosure label={label} open={open} onToggle={() => {
    if (view) view.setIssueSectionOpen(name, !open);
    else setLocalOpen(!open);
  }}>{children}</IssueDisclosure>;
}
