import type { Squad } from "@baton/core";
import { t } from "../i18n";

/** Original Baton topology illustration distinguishing the four squad collaboration topologies. */
export function SquadModeDiagram({ mode, compact = false }: {
  mode: Squad["mode"];
  compact?: boolean;
}) {
  if (mode === "unknown") return null;
  const leaderLabel = t("squadDiagramLeaderNode");
  const memberLabel = t("squadDiagramMemberNode");
  const svgSize = compact ? "h-12 w-full max-w-52" : "h-20 w-full max-w-64";

  if (mode === "leader_dispatch") {
    return (
      <div className={`flex items-center justify-center rounded-control border border-divider bg-canvas ${compact ? "px-3 py-2" : "px-4 py-4"}`}>
        <svg aria-hidden="true" viewBox="0 0 240 88" className={svgSize}>
          <line x1="120" y1="28" x2="46" y2="62" stroke="var(--color-info-ink)" strokeWidth="1.5" strokeDasharray="3 3" />
          <line x1="120" y1="30" x2="120" y2="60" stroke="var(--color-info-ink)" strokeWidth="1.5" strokeDasharray="3 3" />
          <line x1="120" y1="28" x2="194" y2="62" stroke="var(--color-info-ink)" strokeWidth="1.5" strokeDasharray="3 3" />
          <rect x="88" y="6" width="64" height="24" rx="12" fill="var(--color-info-ink)" />
          <text x="120" y="22" textAnchor="middle" fill="var(--color-surface)" fontSize="11" fontWeight="600">{leaderLabel}</text>
          {[46, 120, 194].map(cx => (
            <g key={cx}>
              <rect x={cx - 24} y="60" width="48" height="22" rx="6" fill="var(--color-surface)" stroke="var(--color-border-strong)" strokeWidth="1.25" />
              <text x={cx} y="75" textAnchor="middle" fill="var(--color-ink)" fontSize="10.5">{memberLabel}</text>
            </g>
          ))}
        </svg>
      </div>
    );
  }

  if (mode === "direct_handoff") {
    return (
      <div className={`grid justify-items-center gap-2 rounded-control border border-divider bg-canvas ${compact ? "px-3 py-2" : "px-4 py-4"}`}>
        <svg aria-hidden="true" viewBox="0 0 240 88" className={svgSize}>
          <line x1="70" y1="71" x2="170" y2="71" stroke="var(--color-online)" strokeWidth="1.75" />
          <path d="M164 67 171 71 164 75M76 67 69 71 76 75" fill="none" stroke="var(--color-online)" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" />
          <path d="M62 60 Q92 32 104 26" fill="none" stroke="var(--color-muted)" strokeWidth="1.25" strokeDasharray="3 3" />
          <path d="M178 60 Q148 32 136 26" fill="none" stroke="var(--color-muted)" strokeWidth="1.25" strokeDasharray="3 3" />
          <rect x="88" y="6" width="64" height="24" rx="12" fill="var(--color-info-surface)" stroke="var(--color-info-ink)" strokeWidth="1.25" />
          <text x="120" y="22" textAnchor="middle" fill="var(--color-info-ink)" fontSize="11" fontWeight="600">{leaderLabel}</text>
          {[46, 194].map(cx => (
            <g key={cx}>
              <rect x={cx - 24} y="60" width="48" height="22" rx="6" fill="var(--color-surface)" stroke="var(--color-online)" strokeWidth="1.25" />
              <text x={cx} y="75" textAnchor="middle" fill="var(--color-ink)" fontSize="10.5">{memberLabel}</text>
            </g>
          ))}
        </svg>
        {!compact && (
          <span className="rounded-full bg-surface px-2.5 py-0.5 text-dense font-medium text-muted ring-1 ring-divider">
            {t("squadDiagramCapPill")}
          </span>
        )}
      </div>
    );
  }

  if (mode === "parallel_review") {
    return (
      <div className={`grid justify-items-center gap-2 rounded-control border border-divider bg-canvas ${compact ? "px-3 py-2" : "px-4 py-4"}`}>
        <svg aria-hidden="true" viewBox="0 0 240 88" className={svgSize}>
          {[46, 120, 194].map(cx => (
            <g key={cx}>
              <line x1="120" y1="28" x2={cx} y2="58" stroke="var(--color-info-ink)" strokeWidth="1.5" />
              <rect x={cx - 24} y="58" width="48" height="22" rx="6" fill="var(--color-surface)" stroke="var(--color-info-ink)" strokeWidth="1.25" />
              <text x={cx} y="73" textAnchor="middle" fill="var(--color-ink)" fontSize="10.5">{memberLabel}</text>
            </g>
          ))}
          <rect x="84" y="6" width="72" height="24" rx="12" fill="var(--color-info-ink)" />
          <text x="120" y="22" textAnchor="middle" fill="var(--color-surface)" fontSize="11" fontWeight="600">{leaderLabel}</text>
        </svg>
        {!compact && (
          <span className="rounded-full bg-surface px-2.5 py-0.5 text-dense font-medium text-muted ring-1 ring-divider">
            {t("squadDiagramParallelPill")}
          </span>
        )}
      </div>
    );
  }

  const makerLabel = t("squadDiagramMakerNode");
  const checkerLabel = t("squadDiagramCheckerNode");
  return (
    <div className={`grid justify-items-center gap-2 rounded-control border border-divider bg-canvas ${compact ? "px-3 py-2" : "px-4 py-4"}`}>
      <svg aria-hidden="true" viewBox="0 0 240 88" className={svgSize}>
        <line x1="76" y1="68" x2="164" y2="68" stroke="var(--color-warning-ink)" strokeWidth="1.75" />
        <path d="M158 64 165 68 158 72M82 64 75 68 82 72" fill="none" stroke="var(--color-warning-ink)" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" />
        <path d="M188 58 Q156 32 138 26" fill="none" stroke="var(--color-online)" strokeWidth="1.5" strokeDasharray="3 3" />
        <rect x="88" y="6" width="64" height="24" rx="12" fill="var(--color-info-surface)" stroke="var(--color-info-ink)" strokeWidth="1.25" />
        <text x="120" y="22" textAnchor="middle" fill="var(--color-info-ink)" fontSize="11" fontWeight="600">{leaderLabel}</text>
        <rect x="20" y="58" width="56" height="22" rx="6" fill="var(--color-surface)" stroke="var(--color-border-strong)" strokeWidth="1.25" />
        <text x="48" y="73" textAnchor="middle" fill="var(--color-ink)" fontSize="10.5">{makerLabel}</text>
        <rect x="164" y="58" width="56" height="22" rx="6" fill="var(--color-surface)" stroke="var(--color-warning-ink)" strokeWidth="1.25" />
        <text x="192" y="73" textAnchor="middle" fill="var(--color-ink)" fontSize="10.5">{checkerLabel}</text>
      </svg>
      {!compact && (
        <span className="rounded-full bg-surface px-2.5 py-0.5 text-dense font-medium text-muted ring-1 ring-divider">
          {t("squadDiagramMakerCheckerPill")}
        </span>
      )}
    </div>
  );
}
