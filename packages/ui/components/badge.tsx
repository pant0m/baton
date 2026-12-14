import type { ReactNode } from "react";

export type BadgeTone = "info" | "neutral" | "success" | "warning" | "danger" | "accent";

const toneClassNames: Record<BadgeTone, string> = {
  info: "bg-info-surface text-info-ink ring-info-ink/15",
  neutral: "bg-surface-subtle text-muted ring-divider",
  success: "bg-success-surface text-success-ink ring-success-ink/15",
  warning: "bg-warning-surface text-warning-ink ring-warning-ink/15",
  danger: "bg-danger-surface text-danger-ink ring-danger-ink/15",
  accent: "bg-accent-surface text-accent-ink ring-accent-ink/15",
};

export function Badge({ children, tone = "info", className = "" }: {
  children: ReactNode;
  tone?: BadgeTone;
  className?: string;
}) {
  return (
    <span className={`inline-flex shrink-0 items-center gap-1 rounded-full px-2 py-0.5 text-[11.5px] leading-4 font-medium tabular-nums ring-1 ring-inset ${toneClassNames[tone]} ${className}`}>
      {children}
    </span>
  );
}
