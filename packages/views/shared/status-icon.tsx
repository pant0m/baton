import type { StatusCategory } from "@baton/core";

type StatusIconProps = {
  statusKey: string;
  category?: StatusCategory;
  color?: string;
  isBuiltin?: boolean;
  className?: string;
};

/**
 * Crisp 16x16 inline SVG status glyphs used across Workflows and the Status Library.
 * Built-in statuses use distinct semantic colors; custom statuses tint the category glyph with their swatch color.
 */
export function StatusIcon({ statusKey, category, color, isBuiltin, className = "size-4 shrink-0" }: StatusIconProps) {
  const key = statusKey.toLowerCase();
  const customTint = !isBuiltin && color ? color : undefined;

  if (key === "backlog") {
    const stroke = customTint ?? "#94a3b8";
    return (
      <svg aria-hidden="true" viewBox="0 0 16 16" fill="none" className={className}>
        <circle cx="8" cy="8" r="5.75" stroke={stroke} strokeWidth="1.5" strokeDasharray="2.5 2.5" />
      </svg>
    );
  }

  if (key === "in_review") {
    const stroke = customTint ?? "#10b981";
    return (
      <svg aria-hidden="true" viewBox="0 0 16 16" fill="none" className={className}>
        <circle cx="8" cy="8" r="5.75" stroke={stroke} strokeWidth="1.5" strokeOpacity="0.35" />
        <path d="M8 2.25A5.75 5.75 0 1 1 2.25 8" stroke={stroke} strokeWidth="1.75" strokeLinecap="round" />
        <path d="M8 4.5V8h3.5A3.5 3.5 0 1 1 8 4.5Z" fill={stroke} />
      </svg>
    );
  }

  if (key === "blocked") {
    const stroke = customTint ?? "#ef4444";
    return (
      <svg aria-hidden="true" viewBox="0 0 16 16" fill="none" className={className}>
        <circle cx="8" cy="8" r="5.75" stroke={stroke} strokeWidth="1.5" />
        <path d="M4.25 11.75 11.75 4.25" stroke={stroke} strokeWidth="1.5" strokeLinecap="round" />
      </svg>
    );
  }

  if (key === "done" || key === "completed" || category === "done") {
    const fill = customTint ?? "#3b82f6";
    return (
      <svg aria-hidden="true" viewBox="0 0 16 16" fill="none" className={className}>
        <circle cx="8" cy="8" r="6.5" fill={fill} />
        <path d="M5.25 8.2 7.1 10.05 10.9 6.1" stroke="#ffffff" strokeWidth="1.65" strokeLinecap="round" strokeLinejoin="round" />
      </svg>
    );
  }

  if (key === "cancelled" || key === "canceled" || category === "closed") {
    const stroke = customTint ?? "#94a3b8";
    return (
      <svg aria-hidden="true" viewBox="0 0 16 16" fill="none" className={className}>
        <circle cx="8" cy="8" r="5.75" stroke={stroke} strokeWidth="1.5" />
        <path d="M5.75 5.75 10.25 10.25M10.25 5.75 5.75 10.25" stroke={stroke} strokeWidth="1.5" strokeLinecap="round" />
      </svg>
    );
  }

  if (key === "in_progress" || key === "doing" || category === "started") {
    const stroke = customTint ?? "#f59e0b";
    return (
      <svg aria-hidden="true" viewBox="0 0 16 16" fill="none" className={className}>
        <circle cx="8" cy="8" r="5.75" stroke={stroke} strokeWidth="1.5" />
        <path d="M8 4.25A3.75 3.75 0 0 1 8 11.75V4.25Z" fill={stroke} />
      </svg>
    );
  }

  if (key === "todo" || category === "unstarted") {
    const stroke = customTint ?? "#64748b";
    return (
      <svg aria-hidden="true" viewBox="0 0 16 16" fill="none" className={className}>
        <circle cx="8" cy="8" r="5.75" stroke={stroke} strokeWidth="1.5" />
      </svg>
    );
  }

  const fallback = color ?? "#94a3b8";
  return (
    <svg aria-hidden="true" viewBox="0 0 16 16" fill="none" className={className}>
      <circle cx="8" cy="8" r="5.75" stroke={fallback} strokeWidth="1.5" />
      <circle cx="8" cy="8" r="2" fill={fallback} />
    </svg>
  );
}
