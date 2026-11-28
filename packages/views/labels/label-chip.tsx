import type { LabelSummary } from "@baton/core";
import { CloseIcon } from "@baton/ui";
import { format, t } from "../i18n";

const fallbackColor = "#71717a";

export function labelColor(color: string) {
  return /^#[0-9a-f]{6}$/iu.test(color) ? color : fallbackColor;
}

// Tinting against the theme surface keeps every hue readable on light and dark backgrounds alike.
export function labelTint(color: string) {
  const safe = labelColor(color);
  return {
    backgroundColor: `color-mix(in srgb, ${safe} 12%, var(--color-surface))`,
    borderColor: `color-mix(in srgb, ${safe} 32%, var(--color-divider))`,
  };
}

export function LabelDot({ color, className = "" }: { color: string; className?: string }) {
  return <span aria-hidden="true" className={`inline-block size-1.5 shrink-0 rounded-full ${className}`}
    style={{ backgroundColor: labelColor(color) }} />;
}

export function LabelChip({ label, size = "sm", onRemove }: {
  label: LabelSummary;
  size?: "xs" | "sm";
  onRemove?: () => void;
}) {
  const sizing = size === "xs" ? "h-[1.125rem] gap-1 px-1.5 text-[11px]" : "h-5 gap-1.5 px-2 text-[11.5px]";
  return (
    <span data-label-chip="" title={label.name} style={labelTint(label.color)}
      className={`inline-flex max-w-40 min-w-0 shrink-0 items-center rounded-full border leading-4 font-medium text-ink ${sizing}`}>
      <LabelDot color={label.color} />
      <span className="truncate">{label.name}</span>
      {onRemove && <button type="button" onClick={onRemove} aria-label={format(t("labelRemove"), { name: label.name })}
        className="-me-1 inline-flex size-3.5 shrink-0 cursor-pointer items-center justify-center rounded-full text-muted transition-colors hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-action [&_svg]:size-3">
        <CloseIcon />
      </button>}
    </span>
  );
}

export function LabelChips({ labels, max = 3, size = "xs", className = "" }: {
  labels: readonly LabelSummary[];
  max?: number;
  size?: "xs" | "sm";
  className?: string;
}) {
  if (!labels.length) return null;
  const shown = labels.slice(0, max);
  const hidden = labels.length - shown.length;
  return (
    <span className={`flex min-w-0 flex-wrap items-center gap-1 ${className}`}>
      {shown.map(label => <LabelChip key={label.id} label={label} size={size} />)}
      {hidden > 0 && <span className="shrink-0 text-[11px] leading-4 font-medium tabular-nums text-muted"
        title={labels.slice(max).map(label => label.name).join("、")}
        aria-label={format(t("labelMore"), { count: hidden })}>+{hidden}</span>}
    </span>
  );
}
