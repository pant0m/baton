export interface BarChartItem {
  key: string;
  label: string;
  /** Axis tick text; falls back to label. */
  shortLabel?: string;
  value: number;
  formattedValue: string;
  subtitle?: string;
  /** Optional multi-line breakdown rows shown inside the hover tooltip card. */
  tooltipLines?: readonly string[];
}

const gridlines = [0, 25, 50, 75, 100] as const;
const maxTicks = 10;

// Keep the newest bar labelled and thin the rest evenly so long ranges never crowd the axis.
function tickStep(count: number) {
  return Math.ceil(count / maxTicks);
}

function showsTick(index: number, count: number) {
  return (count - 1 - index) % tickStep(count) === 0;
}

function splitTooltipLine(line: string): readonly [string, string] | null {
  const match = /^([^:\uFF1A]+)[:\uFF1A]\s*(.+)$/u.exec(line);
  return match?.[1] && match[2] ? [match[1].trim(), match[2].trim()] : null;
}

function tooltipAlignment(index: number, count: number) {
  if (count <= 1) return "left-1/2 -translate-x-1/2";
  if (index === 0 || (count > 4 && index <= 1)) return "left-0";
  if (index === count - 1 || (count > 4 && index >= count - 2)) return "right-0";
  return "left-1/2 -translate-x-1/2";
}

function TooltipContent({ item }: { item: BarChartItem }) {
  const lines = item.tooltipLines;
  if (!lines || lines.length === 0) {
    return (
      <>
        <span className="block font-medium text-ink">{item.label}</span>
        <span className="block tabular-nums">{item.formattedValue}</span>
        {item.subtitle && <span className="block text-muted tabular-nums">{item.subtitle}</span>}
      </>
    );
  }
  const parsed = lines.map(line => ({ line, pair: splitTooltipLine(line) }));
  const pairIndexes = parsed.flatMap((entry, index) => (entry.pair ? [index] : []));
  const summaryIndex = pairIndexes.length >= 2 ? pairIndexes.at(-1) : -1;
  return (
    <>
      <span className="block border-b border-divider/70 pb-1.5 font-semibold text-ink">{item.label}</span>
      <span className="mt-1.5 grid gap-1 tabular-nums">
        {parsed.map(({ line, pair }, lineIndex) => {
          if (pair) {
            const isSummary = lineIndex === summaryIndex;
            return (
              <span key={`${lineIndex}-${line}`}
                className={`flex items-baseline justify-between gap-4 ${
                  isSummary ? "mt-0.5 border-t border-divider/70 pt-1.5 font-semibold text-ink" : "text-muted"
                }`}>
                <span>{pair[0]}</span>
                <span className={isSummary ? "font-semibold text-ink" : "font-medium text-ink"}>{pair[1]}</span>
              </span>
            );
          }
          const followsPair = lineIndex > 0 && parsed[lineIndex - 1]?.pair !== null;
          return (
            <span key={`${lineIndex}-${line}`}
              className={`block ${followsPair ? "mt-0.5 border-t border-divider/60 pt-1 text-dense text-muted" : "text-muted"}`}>
              {line}
            </span>
          );
        })}
      </span>
    </>
  );
}

export function BarChart({ items, ariaLabel, emptyLabel, height = 176, formatTick, showValues = false }: {
  items: readonly BarChartItem[];
  ariaLabel: string;
  emptyLabel: string;
  height?: number;
  /** Optional formatter for Y-axis scale ticks (max, 50%, 0). */
  formatTick?: (value: number) => string;
  /** Prints each bar's formatted value above it; ignored for dense charts. */
  showValues?: boolean;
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
    <div role="group" aria-label={ariaLabel} className="flex min-w-0 gap-2.5">
      {formatTick && (
        <div aria-hidden="true"
          className={`flex shrink-0 flex-col justify-between text-right text-dense leading-none text-muted tabular-nums select-none ${showValues && !dense ? "mt-4" : ""}`}
          style={{ height }}>
          <span>{formatTick(max)}</span>
          <span>{formatTick(max / 2)}</span>
          <span>{formatTick(0)}</span>
        </div>
      )}
      <div className="grid min-w-0 flex-1 grid-cols-[minmax(0,1fr)] gap-2">
        <div className={`relative ${showValues && !dense ? "mt-4" : ""}`} style={{ height }}>
          <div aria-hidden="true" className="pointer-events-none absolute inset-0">
            {gridlines.map(line => (
              <div key={line} className={`absolute inset-x-0 border-t ${line === 0 ? "border-divider" : "border-dashed border-divider/70"}`}
                style={{ bottom: `${line}%` }} />
            ))}
          </div>
          <ul className={`relative flex h-full items-end ${dense ? "gap-0.5" : "gap-1.5"}`}>
            {items.map((item, index) => {
              const share = Math.max(0, item.value) / max;
              const detail = [item.label, item.formattedValue, item.subtitle].filter(Boolean).join(" · ");
              const hasRichTooltip = Boolean(item.tooltipLines && item.tooltipLines.length > 0);
              return (
                <li key={item.key}
                  className="group relative flex h-full min-w-0 flex-1 items-end justify-center rounded-t-[0.3125rem] transition-colors hover:bg-surface-subtle/60">
                  <span className="sr-only">{detail}</span>
                  {showValues && !dense && (
                    <span aria-hidden="true" data-bar-value=""
                      className="pointer-events-none absolute inset-x-0 truncate text-center text-dense leading-none text-muted tabular-nums"
                      style={{ bottom: `calc(${share * 100}% + 0.25rem)` }}>
                      {item.formattedValue}
                    </span>
                  )}
                  <span aria-hidden="true"
                    className="block w-full max-w-10 rounded-t-[0.3125rem] bg-chart/85 transition-colors duration-(--duration-micro) group-hover:bg-chart"
                    style={{ height: `${share * 100}%`, minHeight: item.value > 0 ? 3 : 0 }} />
                  <span aria-hidden="true"
                    className={`pointer-events-none absolute bottom-full z-20 mb-2 w-max max-w-64 wrap-anywhere border border-divider bg-surface text-caption text-ink opacity-0 shadow-(--shadow-popover) transition-opacity duration-(--duration-micro) ease-(--ease-out-quart) group-hover:opacity-100 group-focus-within:opacity-100 motion-reduce:transition-none ${
                      hasRichTooltip ? "min-w-44 rounded-panel px-3 py-2.5" : "rounded-control px-2.5 py-1.5"
                    } ${tooltipAlignment(index, items.length)}`}>
                    <TooltipContent item={item} />
                  </span>
                </li>
              );
            })}
          </ul>
        </div>
        {/* A label stays within the slots up to the next label and inside the chart; hovering shows the full text. */}
        <div aria-hidden="true" className={`flex overflow-x-clip ${dense ? "gap-0.5" : "gap-1.5"}`}>
          {items.map((item, index) => {
            const step = tickStep(items.length);
            const last = step > 1 && index === items.length - 1;
            return (
              <span key={item.key}
                className={`relative min-w-0 flex-1 overflow-visible text-center text-dense whitespace-nowrap text-muted tabular-nums ${last ? "text-right" : ""}`}>
                {showsTick(index, items.length) && (
                  <span data-bar-label="" title={item.label}
                    className={`max-w-full truncate align-top ${last ? "absolute top-0 right-0" : "inline-block"}`}
                    style={step > 1 ? { maxWidth: `calc(${step * 100}% + ${step - 1} * ${dense ? "0.125rem" : "0.375rem"})` } : undefined}>
                    {item.shortLabel ?? item.label}
                  </span>
                )}
              </span>
            );
          })}
        </div>
      </div>
    </div>
  );
}
