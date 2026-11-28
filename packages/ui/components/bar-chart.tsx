export interface BarChartItem {
  key: string;
  label: string;
  /** Axis tick text; falls back to label. */
  shortLabel?: string;
  value: number;
  formattedValue: string;
  subtitle?: string;
}

const gridlines = [0, 25, 50, 75, 100] as const;
const maxTicks = 10;

// Keep the newest bar labelled and thin the rest evenly so long ranges never crowd the axis.
function showsTick(index: number, count: number) {
  const step = Math.ceil(count / maxTicks);
  return (count - 1 - index) % step === 0;
}

export function BarChart({ items, ariaLabel, emptyLabel, height = 176 }: {
  items: readonly BarChartItem[];
  ariaLabel: string;
  emptyLabel: string;
  height?: number;
}) {
  const max = items.reduce((largest, item) => Math.max(largest, item.value), 0);
  if (!items.length || max <= 0) {
    return (
      <div role="group" aria-label={ariaLabel}
        className="flex items-center justify-center rounded-control border border-dashed border-divider text-caption text-muted"
        style={{ height }}>
        {emptyLabel}
      </div>
    );
  }
  const dense = items.length > 20;
  return (
    <div role="group" aria-label={ariaLabel} className="grid min-w-0 gap-2">
      <div className="relative" style={{ height }}>
        <div aria-hidden="true" className="pointer-events-none absolute inset-0">
          {gridlines.map(line => (
            <div key={line} className={`absolute inset-x-0 border-t ${line === 0 ? "border-divider" : "border-dashed border-divider/70"}`}
              style={{ bottom: `${line}%` }} />
          ))}
        </div>
        <ul className={`relative flex h-full items-end ${dense ? "gap-0.5" : "gap-1.5"}`}>
          {items.map(item => {
            const share = Math.max(0, item.value) / max;
            const detail = [item.label, item.formattedValue, item.subtitle].filter(Boolean).join(" · ");
            return (
              <li key={item.key} className="group relative flex h-full min-w-0 flex-1 items-end justify-center">
                <span className="sr-only">{detail}</span>
                <span aria-hidden="true"
                  className="block w-full max-w-10 rounded-t-[0.25rem] bg-action/85 transition-colors group-hover:bg-action"
                  style={{ height: `${share * 100}%`, minHeight: item.value > 0 ? 2 : 0 }} />
                <span aria-hidden="true"
                  className="pointer-events-none absolute bottom-full left-1/2 z-10 mb-1 hidden -translate-x-1/2 rounded-control border border-divider bg-surface px-2 py-1 text-caption whitespace-nowrap text-ink shadow-(--shadow-popover) group-hover:block">
                  <span className="block font-medium">{item.label}</span>
                  <span className="block tabular-nums">{item.formattedValue}</span>
                  {item.subtitle && <span className="block text-muted tabular-nums">{item.subtitle}</span>}
                </span>
              </li>
            );
          })}
        </ul>
      </div>
      <div aria-hidden="true" className={`flex ${dense ? "gap-0.5" : "gap-1.5"}`}>
        {items.map((item, index) => (
          <span key={item.key} className="min-w-0 flex-1 overflow-visible text-center text-[11px] whitespace-nowrap text-muted tabular-nums">
            {showsTick(index, items.length) ? item.shortLabel ?? item.label : ""}
          </span>
        ))}
      </div>
    </div>
  );
}
