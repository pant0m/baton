import type { ReactNode } from "react";

export type AvatarKind = "agent" | "member" | "squad";
export type AvatarSize = "xs" | "sm" | "md" | "lg";

const palettes = [
  "bg-[#e6f3f2] text-[#115051] ring-[#cde5e4]",
  "bg-[#e8eff7] text-[#1d466d] ring-[#d0e0f0]",
  "bg-[#eef2e8] text-[#355622] ring-[#dae5cd]",
  "bg-[#f5eee4] text-[#6d4517] ring-[#e8dac5]",
  "bg-[#f1ebf5] text-[#4f326b] ring-[#dfd3ea]",
  "bg-[#f6eaec] text-[#782c39] ring-[#ead2d7]",
] as const;

const sizeClasses: Record<AvatarSize, string> = {
  xs: "size-5 text-[10px]",
  sm: "size-7 text-[11px]",
  md: "size-9 text-caption",
  lg: "size-11 text-body",
};

const shapeClasses: Record<AvatarKind, string> = {
  agent: "rounded-lg",
  member: "rounded-full",
  squad: "rounded-xl",
};

function hashSeed(input: string): number {
  let hash = 0;
  for (const ch of input) {
    hash = ((hash << 5) - hash + (ch.codePointAt(0) ?? 0)) | 0;
  }
  return Math.abs(hash);
}

function initialsOf(name: string): string {
  const trimmed = name.trim();
  if (!trimmed) return "?";
  const parts = trimmed.split(/\s+/u).filter(Boolean);
  if (parts.length >= 2) {
    const first = [...(parts[0] ?? "")][0] ?? "";
    const second = [...(parts[1] ?? "")][0] ?? "";
    if (/^[a-z0-9]$/iu.test(first) && /^[a-z0-9]$/iu.test(second)) {
      return `${first}${second}`.toUpperCase();
    }
  }
  const chars = [...trimmed];
  const first = chars[0] ?? "?";
  if (/[\u3400-\u9fff]/u.test(first)) return first;
  return chars.slice(0, 2).join("").toUpperCase();
}

export function Avatar({ name, kind = "agent", size = "md", badge, className = "" }: {
  name: string;
  kind?: AvatarKind;
  size?: AvatarSize;
  badge?: ReactNode;
  className?: string;
}) {
  const palette = palettes[hashSeed(`${kind}:${name}`) % palettes.length]!;
  return (
    <span className={`relative inline-flex shrink-0 select-none ${className}`} aria-hidden="true">
      <span className={`inline-flex items-center justify-center font-semibold ring-1 ring-inset ${sizeClasses[size]} ${shapeClasses[kind]} ${palette}`}>
        {initialsOf(name)}
      </span>
      {badge && (
        <span className="absolute -right-0.5 -bottom-0.5 flex items-center justify-center rounded-full bg-surface p-0.5">
          {badge}
        </span>
      )}
    </span>
  );
}

export interface AvatarGroupItem {
  key: string;
  name: string;
  kind?: AvatarKind;
}

export function AvatarGroup({ items, max = 4, size = "sm" }: {
  items: readonly AvatarGroupItem[];
  max?: number;
  size?: AvatarSize;
}) {
  const visible = items.slice(0, max);
  const overflow = items.length - visible.length;
  return (
    <div className="flex items-center -space-x-1.5" aria-hidden="true">
      {visible.map(item => (
        <Avatar key={item.key} name={item.name} kind={item.kind} size={size} className="ring-2 ring-surface" />
      ))}
      {overflow > 0 && (
        <span className={`inline-flex items-center justify-center rounded-full bg-surface-subtle font-medium text-muted ring-2 ring-surface tabular-nums ${sizeClasses[size]}`}>
          +{overflow}
        </span>
      )}
    </div>
  );
}
