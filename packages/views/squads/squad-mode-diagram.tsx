import type { Squad } from "@baton/core";
import { tSquads } from "../i18n/zh-squads";

/** Original Baton topology illustration distinguishing hub-and-spoke dispatch from peer handoff. */
export function SquadModeDiagram({ mode, compact = false }: {
  mode: Squad["mode"];
  compact?: boolean;
}) {
  if (mode !== "leader_dispatch" && mode !== "direct_handoff") return null;
  const leaderLabel = tSquads("squadDiagramLeaderNode");
  const memberLabel = tSquads("squadDiagramMemberNode");

  if (mode === "leader_dispatch") {
    return (
      <div className={`flex items-center justify-center rounded-control border border-divider bg-canvas ${compact ? "px-3 py-2" : "px-4 py-4"}`}>
        <svg aria-hidden="true" viewBox="0 0 240 88" className={compact ? "h-12 w-full max-w-52" : "h-20 w-full max-w-64"}>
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

  return (
    <div className={`grid justify-items-center gap-2 rounded-control border border-divider bg-canvas ${compact ? "px-3 py-2" : "px-4 py-4"}`}>
      <svg aria-hidden="true" viewBox="0 0 240 88" className={compact ? "h-12 w-full max-w-52" : "h-20 w-full max-w-64"}>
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
        <span className="rounded-full bg-surface px-2.5 py-0.5 text-[11px] font-medium text-muted ring-1 ring-divider">
          {tSquads("squadDiagramCapPill")}
        </span>
      )}
    </div>
  );
}
