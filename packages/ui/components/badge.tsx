import type { ReactNode } from "react";

export type BadgeTone = "info" | "neutral" | "success" | "warning" | "danger";

const toneClassNames: Record<BadgeTone, string> = {
  info: "bg-info-surface text-action",
  neutral: "bg-surface-subtle text-muted",
  success: "bg-success-surface text-success-ink",
  warning: "bg-warning-surface text-warning-ink",
  danger: "bg-danger-surface text-danger-ink",
};

export function Badge({ children, tone = "info", className = "" }: {
  children: ReactNode;
  tone?: BadgeTone;
  className?: string;
}) {
  return (
    <span className={`inline-flex items-center gap-1 rounded-control px-2 py-0.5 text-caption font-medium ${toneClassNames[tone]} ${className}`}>
      {children}
    </span>
  );
}
