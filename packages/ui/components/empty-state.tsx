import type { ReactNode } from "react";

export function EmptyState({ icon, title, description, action, className = "" }: {
  icon?: ReactNode;
  title: string;
  description?: string;
  action?: ReactNode;
  className?: string;
}) {
  return (
    <div className={`grid justify-items-center gap-3 rounded-panel border border-dashed border-border-strong bg-surface px-6 py-10 text-center ${className}`}>
      {icon && (
        <div className="flex size-11 items-center justify-center rounded-full bg-surface-subtle text-muted">
          {icon}
        </div>
      )}
      <div className="grid max-w-md gap-1">
        <p className="font-medium text-ink">{title}</p>
        {description && <p className="text-caption text-muted">{description}</p>}
      </div>
      {action && <div className="pt-1">{action}</div>}
    </div>
  );
}
