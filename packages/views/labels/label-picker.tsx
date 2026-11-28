import type { LabelSummary } from "@baton/core";
import { CheckIcon } from "@baton/ui";
import { labelTint, LabelDot } from "./label-chip";

/** Toggle strip: each workspace label is a pressed/unpressed button, so the selection reads like the chips it produces. */
export function LabelPicker({ label, labels, selected, disabled, onToggle }: {
  label: string;
  labels: readonly LabelSummary[];
  selected: readonly string[];
  disabled?: boolean;
  onToggle: (id: string) => void;
}) {
  return (
    <div role="group" aria-label={label} className="flex flex-wrap gap-1.5">
      {labels.map(item => {
        const pressed = selected.includes(item.id);
        return (
          <button key={item.id} type="button" aria-pressed={pressed} disabled={disabled} title={item.name}
            onClick={() => onToggle(item.id)} style={pressed ? labelTint(item.color) : undefined}
            className={`inline-flex h-6 max-w-44 min-w-0 cursor-pointer items-center gap-1.5 rounded-full border px-2 text-caption leading-4 font-medium transition-colors
              focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action disabled:cursor-not-allowed disabled:opacity-60 ${
              pressed ? "text-ink" : "border-divider bg-surface text-muted hover:border-border-strong hover:text-ink"}`}>
            <LabelDot color={item.color} />
            <span className="truncate">{item.name}</span>
            {pressed && <span className="-me-0.5 text-ink [&_svg]:size-3"><CheckIcon /></span>}
          </button>
        );
      })}
    </div>
  );
}
