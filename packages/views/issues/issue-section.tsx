import type { IssueSection as Section } from "@baton/core";
import { ArrowDownIcon, Button } from "@baton/ui";
import { Suspense, useId, useState, type ReactNode } from "react";
import { t } from "../i18n";
import { useWorkspace } from "../platform/workspace-guard";
import { useOptionalIssueView } from "../shared/issue-view-provider";

export function IssueDisclosure({ label, description, open, onToggle, summary, children }: {
  label: string; description?: string; open: boolean; onToggle: () => void; summary?: ReactNode; children: ReactNode;
}) {
  const panel = useId();
  return <div className="grid min-w-0 gap-1">
    <Button variant="ghost" size="sm" aria-label={label} aria-description={description} aria-expanded={open} aria-controls={open ? panel : undefined}
      className="min-w-0 justify-start gap-2 px-1.5 text-start" onClick={onToggle}>
      <span aria-hidden="true" className={open ? "" : "-rotate-90"}><ArrowDownIcon /></span>
      <span className="min-w-0 text-control wrap-anywhere">{label}</span>
      {summary && <span className="ms-auto">{summary}</span>}
    </Button>
    {open && <div id={panel} className="min-w-0">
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
