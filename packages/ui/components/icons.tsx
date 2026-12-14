import type { ReactNode } from "react";

export function Icon({ children, className = "size-4 shrink-0" }: { children: ReactNode; className?: string }) {
  return (
    <svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor"
      strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" className={className}>
      {children}
    </svg>
  );
}

export function LockIcon({ className = "size-3 shrink-0" }: { className?: string }) {
  return <Icon className={className}>
    <rect x="5" y="11" width="14" height="10" rx="2" />
    <path d="M8 11V7a4 4 0 0 1 8 0v4" />
  </Icon>;
}

export function ChecklistIcon() {
  return <Icon><rect x="5" y="3" width="14" height="18" rx="2" />
    <path d="m8 9 1.5 1.5L12 8m2 2h2m-8 5 1.5 1.5L12 14m2 2h2" />
  </Icon>;
}

export function ProjectBoardIcon() {
  return <Icon><rect x="2.5" y="4.5" width="19" height="15" rx="2" />
    <path d="M9 5v14m6-14v14m-10-9h1.5m5 3H13m4.5-2H19" />
  </Icon>;
}

export function BotIcon() {
  return <Icon><rect x="4" y="8" width="16" height="11" rx="3" />
    <path d="M12 8V4m-2 0h4M4 12H2m18 0h2M9 12v2m6-2v2" />
  </Icon>;
}

export function TeamIcon() {
  return <Icon><circle cx="12" cy="5.5" r="2.5" />
    <circle cx="5.5" cy="16" r="2.5" /><circle cx="18.5" cy="16" r="2.5" />
    <path d="m10.5 8-3 5.5m6-5.5 3 5.5M8 16h8" />
  </Icon>;
}

export function SpeechIcon() {
  return <Icon><path d="M12 4c5.4 0 9 2.9 9 6.8s-3.6 6.7-9 6.7c-1 0-2-.1-3-.4L5 20v-4.7c-1.3-1.2-2-2.7-2-4.5C3 6.9 6.6 4 12 4Z" />
    <path d="M8 9h8m-8 4h5" />
  </Icon>;
}

export function BadgeRibbonIcon() {
  return <Icon><circle cx="12" cy="9" r="5.5" />
    <path d="m8.5 13.5-2 6.5 3.5-1 2 2 2-2 3.5 1-2-6.5m-6-4.5 2 2 3-3" />
  </Icon>;
}

export function TerminalIcon() {
  return <Icon><rect x="3" y="4" width="18" height="16" rx="2" />
    <path d="m7 9 3 3-3 3m6 0h4" />
  </Icon>;
}

export function StatusListIcon() {
  return <Icon><circle cx="5.5" cy="6" r="1.5" /><circle cx="5.5" cy="12" r="1.5" />
    <circle cx="5.5" cy="18" r="1.5" /><path d="M10 6h10m-10 6h7m-7 6h9" />
  </Icon>;
}

export function FlowchartIcon() {
  return <Icon><rect x="9" y="3" width="6" height="5" rx="1" />
    <rect x="3" y="16" width="6" height="5" rx="1" /><rect x="15" y="16" width="6" height="5" rx="1" />
    <path d="M12 8v4m-6 4v-4h12v4" />
  </Icon>;
}

export function KeyIcon() {
  return <Icon><path d="M13 11a4.5 4.5 0 1 0-4 2.5l5.5 5.5H19v-4h-2v-2h-2Z" />
    <circle cx="8.5" cy="9" r="1" />
  </Icon>;
}

export function ConnectorIcon() {
  return <Icon><path d="M8 3v5m8-5v5M5 8h14m-2 0v3a5 5 0 0 1-10 0V8m5 8v2c0 2-1.5 3-4 3" /></Icon>;
}

export function BarChartIcon() {
  return <Icon><path d="M3.5 20.5h17" />
    <rect x="5" y="11" width="3.5" height="7" rx="0.75" /><rect x="10.25" y="5" width="3.5" height="13" rx="0.75" />
    <rect x="15.5" y="8.5" width="3.5" height="9.5" rx="0.75" />
  </Icon>;
}

export function MenuIcon() {
  return <Icon><path d="M4 6h16M4 12h16M4 18h16" /></Icon>;
}

export function CloseIcon() {
  return <Icon><path d="m6 6 12 12M18 6 6 18" /></Icon>;
}

export function CollapseSidebarIcon() {
  return <Icon><rect x="3" y="4" width="18" height="16" rx="2" />
    <path d="M9 4v16m7.5-11-3 3 3 3" />
  </Icon>;
}

export function ExpandSidebarIcon() {
  return <Icon><rect x="3" y="4" width="18" height="16" rx="2" />
    <path d="M9 4v16m4.5-11 3 3-3 3" />
  </Icon>;
}

export function LogoutIcon() {
  return <Icon><path d="M11 4H5v16h6m-2-8h11m-4-4 4 4-4 4" /></Icon>;
}

export function SettingsGearIcon() {
  return <Icon>
    <circle cx="12" cy="12" r="3" />
    <path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09a1.65 1.65 0 0 0-1-1.51 1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09a1.65 1.65 0 0 0 1.51-1 1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33h.08a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82v.08a1.65 1.65 0 0 0 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1Z" />
  </Icon>;
}

export function LeadBadgeIcon() {
  return <Icon className="size-3.5 shrink-0">
    <path d="m4 17 1.5-9 4.5 4 2-6 2 6 4.5-4L20 17H4Z" />
  </Icon>;
}

export function MoreHorizontalIcon() {
  return <Icon>
    <circle cx="5" cy="12" r="1.5" fill="currentColor" stroke="none" />
    <circle cx="12" cy="12" r="1.5" fill="currentColor" stroke="none" />
    <circle cx="19" cy="12" r="1.5" fill="currentColor" stroke="none" />
  </Icon>;
}

export function CopyIcon() {
  return <Icon className="size-3.5 shrink-0">
    <rect x="9" y="9" width="11" height="11" rx="2" />
    <path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1" />
  </Icon>;
}

export function CheckIcon() {
  return <Icon className="size-3.5 shrink-0"><path d="m5 12 4.5 4.5L19 7" /></Icon>;
}

export function ArrowDownIcon() {
  return <Icon className="size-3.5 shrink-0"><path d="M12 5v14m-6-6 6 6 6-6" /></Icon>;
}

export function ArrowLeftIcon() {
  return <Icon><path d="M19 12H5m6-6-6 6 6 6" /></Icon>;
}

export function ArrowUpIcon() {
  return <Icon className="size-3.5 shrink-0"><path d="M12 19V5m-6 6 6-6 6 6" /></Icon>;
}

export function StopIcon() {
  return <svg aria-hidden="true" viewBox="0 0 24 24" className="size-3 shrink-0" fill="currentColor"><rect x="5" y="5" width="14" height="14" rx="2.5" /></svg>;
}

export function EyeIcon() {
  return <Icon className="size-3.5 shrink-0">
    <path d="M2.5 12S6 5.5 12 5.5 21.5 12 21.5 12 18 18.5 12 18.5 2.5 12 2.5 12Z" />
    <circle cx="12" cy="12" r="2.75" />
  </Icon>;
}

export function DownloadIcon() {
  return <Icon className="size-3.5 shrink-0"><path d="M12 4v11m-4.5-4.5L12 15l4.5-4.5M5 19.5h14" /></Icon>;
}

export function SearchIcon() {
  return <Icon className="size-3.5 shrink-0">
    <circle cx="11" cy="11" r="7" />
    <path d="m20 20-3.5-3.5" />
  </Icon>;
}

export function PlusIcon() {
  return <Icon><path d="M12 5v14M5 12h14" /></Icon>;
}

export function SunIcon() {
  return <Icon><circle cx="12" cy="12" r="3.75" />
    <path d="M12 2.75v2m0 14.5v2M2.75 12h2m14.5 0h2M5.46 5.46l1.41 1.41m10.26 10.26 1.41 1.41M5.46 18.54l1.41-1.41M17.13 6.87l1.41-1.41" />
  </Icon>;
}

export function MoonIcon() {
  return <Icon><path d="M19.5 14.6A7.75 7.75 0 0 1 9.4 4.5a7.75 7.75 0 1 0 10.1 10.1Z" /></Icon>;
}

export function MonitorIcon() {
  return <Icon><rect x="3" y="4" width="18" height="12.5" rx="2" />
    <path d="M9 20.5h6m-3-4v4" />
  </Icon>;
}

export function PaletteIcon() {
  return <Icon><circle cx="12" cy="12" r="8.5" />
    <path d="M12 3.5v17a8.5 8.5 0 0 0 0-17Z" fill="currentColor" stroke="none" />
  </Icon>;
}

export function TagIcon() {
  return <Icon><path d="M3.5 12.1V4.75c0-.69.56-1.25 1.25-1.25h7.35c.33 0 .65.13.88.37l7.4 7.4a1.25 1.25 0 0 1 0 1.77l-7.35 7.35a1.25 1.25 0 0 1-1.77 0l-7.4-7.4a1.25 1.25 0 0 1-.36-.89Z" />
    <circle cx="8.25" cy="8.25" r="1.5" />
  </Icon>;
}

export function UserIcon() {
  return <Icon><circle cx="12" cy="8" r="4" />
    <path d="M4.5 20.5c.9-3.6 3.9-5.75 7.5-5.75s6.6 2.15 7.5 5.75" />
  </Icon>;
}

export function SlidersIcon() {
  return <Icon><path d="M4 6h9m4 0h3M4 12h3m4 0h9M4 18h11m4 0h1" />
    <circle cx="15" cy="6" r="2" /><circle cx="9" cy="12" r="2" /><circle cx="17" cy="18" r="2" />
  </Icon>;
}

export function InboxIcon() {
  return <Icon><path d="M3.5 13.5 6 5.25A1.25 1.25 0 0 1 7.2 4.5h9.6c.55 0 1.03.36 1.2.88l2.5 8.12" />
    <path d="M3.5 13.5v5a1.5 1.5 0 0 0 1.5 1.5h14a1.5 1.5 0 0 0 1.5-1.5v-5h-5l-1.5 2.5h-4L8.5 13.5h-5Z" />
  </Icon>;
}

export function HistoryIcon() {
  return <Icon><path d="M4 12a8 8 0 1 0 2.4-5.7L4 8.6" />
    <path d="M4 4.5v4.1h4.1M12 8v4.5l3 1.8" />
  </Icon>;
}

export function ArchiveIcon() {
  return <Icon><rect x="3.5" y="4.5" width="17" height="4" rx="1" />
    <path d="M5 8.5v9.5a1.5 1.5 0 0 0 1.5 1.5h11a1.5 1.5 0 0 0 1.5-1.5V8.5M10 12.5h4" />
  </Icon>;
}

export function ClockIcon() {
  return <Icon><circle cx="12" cy="12" r="8.5" /><path d="M12 7.5V12l3 2" /></Icon>;
}

export function ChevronsUpDownIcon() {
  return <Icon className="size-3.5 shrink-0"><path d="m8 9 4-4 4 4m-8 6 4 4 4-4" /></Icon>;
}

export function SplitPaneIcon() {
  return <Icon className="size-3.5 shrink-0">
    <rect x="3" y="4" width="18" height="16" rx="2" />
    <path d="M10 4v16" />
  </Icon>;
}

export function CollapseColumnIcon() {
  return <Icon className="size-3.5 shrink-0">
    <path d="M6 5v14M15 8l-4 4 4 4" />
  </Icon>;
}

export function MaximizeIcon() {
  return <Icon className="size-3.5 shrink-0">
    <path d="M15 3h6v6M9 21H3v-6M21 3l-7 7M3 21l7-7" />
  </Icon>;
}

export function MinimizeIcon() {
  return <Icon className="size-3.5 shrink-0">
    <path d="M4 14h6v6M20 10h-6V4M14 10l7-7M10 14l-7 7" />
  </Icon>;
}

export function StarIcon({ filled = false, className = "size-3.5 shrink-0" }: { filled?: boolean; className?: string }) {
  return <Icon className={className}>
    <path
      d="m12 3.5 2.63 5.33 5.87.85-4.25 4.14 1 5.85L12 16.9l-5.25 2.77 1-5.85-4.25-4.14 5.87-.85L12 3.5Z"
      fill={filled ? "currentColor" : "none"}
    />
  </Icon>;
}

export function FolderIcon({ className = "size-4 shrink-0" }: { className?: string }) {
  return <Icon className={className}>
    <path d="M3.5 6.5A1.5 1.5 0 0 1 5 5h4.2l1.8 2H19a1.5 1.5 0 0 1 1.5 1.5v9A1.5 1.5 0 0 1 19 19H5a1.5 1.5 0 0 1-1.5-1.5v-11Z" />
  </Icon>;
}

export function PinIcon({ filled = false, className = "size-3.5 shrink-0" }: { filled?: boolean; className?: string }) {
  return <Icon className={className}>
    <path
      d="M9.5 3.5h5l-.75 5.25 3.25 3.5v1.75h-10v-1.75l3.25-3.5-.75-5.25Zm2.5 10.5v6.5"
      fill={filled ? "currentColor" : "none"}
    />
  </Icon>;
}

export function EditIcon({ className = "size-3.5 shrink-0" }: { className?: string }) {
  return <Icon className={className}>
    <path d="M16.5 4.5a2.12 2.12 0 1 1 3 3L8 19l-4 1 1-4L16.5 4.5Z" />
  </Icon>;
}

export function CalendarIcon({ className = "size-3.5 shrink-0" }: { className?: string }) {
  return <Icon className={className}>
    <rect x="3.5" y="5" width="17" height="15.5" rx="2" />
    <path d="M8 3v4m8-4v4M3.5 10h17" />
  </Icon>;
}

export function ExternalLinkIcon({ className = "size-3.5 shrink-0" }: { className?: string }) {
  return <Icon className={className}>
    <path d="M14.5 4.5h5v5m0-5-8.5 8.5M18 13.5v5a1.5 1.5 0 0 1-1.5 1.5h-11A1.5 1.5 0 0 1 4 18.5v-11A1.5 1.5 0 0 1 5.5 6h5" />
  </Icon>;
}

export function LinkIcon({ className = "size-3.5 shrink-0" }: { className?: string }) {
  return <Icon className={className}>
    <path d="M10 13.5a4 4 0 0 0 5.66 0l3-3a4 4 0 0 0-5.66-5.66l-1.5 1.5" />
    <path d="M14 10.5a4 4 0 0 0-5.66 0l-3 3a4 4 0 1 0 5.66 5.66l1.5-1.5" />
  </Icon>;
}

export function TrashIcon({ className = "size-3.5 shrink-0" }: { className?: string }) {
  return <Icon className={className}>
    <path d="M4.5 7h15M9.5 7V4.5a1 1 0 0 1 1-1h3a1 1 0 0 1 1 1V7m-8 0 1 12.5a1.5 1.5 0 0 0 1.5 1.5h6a1.5 1.5 0 0 0 1.5-1.5L17.5 7M10 11v6m4-6v6" />
  </Icon>;
}

export function SignalIcon({ className = "size-3.5 shrink-0" }: { className?: string }) {
  return <Icon className={className}>
    <path d="M5 19v-4m4.7 4v-8m4.6 8V8M19 19V5" />
  </Icon>;
}

export function CircleDashedIcon({ className = "size-3.5 shrink-0" }: { className?: string }) {
  return <Icon className={className}>
    <circle cx="12" cy="12" r="8.5" strokeDasharray="3.2 3.2" />
  </Icon>;
}

export function SwitchModeIcon({ className = "size-3.5 shrink-0" }: { className?: string }) {
  return <Icon className={className}>
    <path d="M4.5 8.5h15m-3.5-3.5 3.5 3.5-3.5 3.5M19.5 15.5h-15m3.5-3.5-3.5 3.5 3.5 3.5" />
  </Icon>;
}

/**
 * Unified disclosure chevron that points right when collapsed and smoothly rotates
 * down (or 180° when `from="down"`) when expanded.
 */
export function DisclosureChevron({
  expanded,
  from = "right",
  className = "size-3 shrink-0",
}: {
  expanded: boolean;
  from?: "right" | "down";
  className?: string;
}) {
  const rotation = from === "down"
    ? (expanded ? "rotate-180" : "")
    : (expanded ? "" : "-rotate-90");
  return (
    <Icon className={`transition-transform duration-(--duration-micro) ease-(--ease-out-quart) motion-reduce:transition-none ${rotation} ${className}`}>
      <path d="m6 9 6 6 6-6" />
    </Icon>
  );
}
