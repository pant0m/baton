const CHART_WIDTH = 280;
const CHART_HEIGHT = 96;
const PAD_LEFT = 24;
const PAD_RIGHT = 12;
const PAD_TOP = 8;
const PAD_BOTTOM = 18;
const PLOT_WIDTH = CHART_WIDTH - PAD_LEFT - PAD_RIGHT;
const PLOT_HEIGHT = CHART_HEIGHT - PAD_TOP - PAD_BOTTOM;

type TrendPoint = { date: string; value: number; reference?: number };
type TrendForecast = { date: string; value: number; slots: number };

const shortDate = (date: string) => date.length >= 10 ? date.slice(5, 10) : date;

export function TrendChart({ label, points, forecast }: {
  label: string; points: readonly TrendPoint[]; forecast?: TrendForecast;
}) {
  const last = points.at(-1);
  if (!last) return null;
  const maxY = Math.max(1, ...points.map(point => Math.max(point.value, point.reference ?? 0)));
  const minY = Math.min(0, ...points.map(point => Math.min(point.value, point.reference ?? 0)));
  const historyIntervals = Math.max(1, points.length - 1);
  const totalSlots = historyIntervals + (forecast?.slots ?? 0);
  const xForIndex = (idx: number) => PAD_LEFT + (idx / totalSlots) * PLOT_WIDTH;
  const yForValue = (value: number) => PAD_TOP + PLOT_HEIGHT * (maxY - value) / (maxY - minY);
  const polyline = (values: number[]) => values.map((value, idx) => `${xForIndex(idx).toFixed(1)},${yForValue(value).toFixed(1)}`).join(" ");
  const referencePolyline = polyline(points.map(point => point.reference ?? 0));
  const completedPolyline = polyline(points.map(point => point.value));
  const lastX = xForIndex(points.length - 1);
  const firstX = xForIndex(0);
  const baselineY = PAD_TOP + PLOT_HEIGHT;
  const completedArea = `${firstX.toFixed(1)},${baselineY.toFixed(1)} ${completedPolyline} ${lastX.toFixed(1)},${baselineY.toFixed(1)}`;
  const forecastX = xForIndex(totalSlots);
  const forecastY = yForValue(forecast?.value ?? 0);
  return (
    <svg
      role="img"
      aria-label={label}
      viewBox={`0 0 ${CHART_WIDTH} ${CHART_HEIGHT}`}
      className="h-24 w-full overflow-visible"
    >
      <title>{label}</title>
      <line
        x1={PAD_LEFT}
        y1={PAD_TOP}
        x2={CHART_WIDTH - PAD_RIGHT}
        y2={PAD_TOP}
        className="stroke-divider/70"
        strokeDasharray="2 3"
        strokeWidth={1}
      />
      <line
        x1={PAD_LEFT}
        y1={baselineY}
        x2={CHART_WIDTH - PAD_RIGHT}
        y2={baselineY}
        className="stroke-divider"
        strokeWidth={1}
      />

      <text x={PAD_LEFT - 4} y={PAD_TOP + 4} textAnchor="end" className="fill-muted text-[9px] tabular-nums">
        {maxY}
      </text>
      <text x={PAD_LEFT - 4} y={baselineY + 3} textAnchor="end" className="fill-muted text-[9px] tabular-nums">
        {minY}
      </text>

      <polygon points={completedArea} className="fill-action/12" />
      {points.length > 1 && (
        <>
          {last.reference !== undefined && (<polyline
            fill="none"
            points={referencePolyline}
            className="stroke-muted/70"
            strokeWidth={1.5}
            strokeLinecap="round"
            strokeLinejoin="round"
          />)}
          <polyline
            fill="none"
            points={completedPolyline}
            className="stroke-action"
            strokeWidth={2}
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        </>
      )}

      {last.reference !== undefined && <circle cx={lastX} cy={yForValue(last.reference)} r={2.2} className="fill-muted/80" />}
      <circle cx={lastX} cy={yForValue(last.value)} r={2.8} className="fill-action" />

      {forecast && (
        <>
          <line
            x1={lastX}
            y1={yForValue(last.value)}
            x2={forecastX}
            y2={forecastY}
            className="stroke-action/75"
            strokeWidth={1.5}
            strokeDasharray="3 3"
          />
          <circle cx={forecastX} cy={forecastY} r={2.5} className="fill-surface stroke-action" strokeWidth={1.5} />
        </>
      )}

      <text x={firstX} y={CHART_HEIGHT - 3} textAnchor="start" className="fill-muted text-[9px] tabular-nums">
        {shortDate(points[0]!.date)}
      </text>
      <text
        x={forecast ? forecastX : lastX}
        y={CHART_HEIGHT - 3}
        textAnchor="end"
        className="fill-muted text-[9px] tabular-nums"
      >
        {shortDate(forecast?.date ?? last.date)}
      </text>
    </svg>
  );
}
