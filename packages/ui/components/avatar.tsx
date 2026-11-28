import type { ReactNode } from "react";

export type AvatarKind = "agent" | "member" | "squad";
export type AvatarSize = "xs" | "sm" | "md" | "lg";

// Each tint pairs a pale light-mode chip with a deep, low-glare dark-mode chip of the same hue.
const palettes = [
  "bg-[#e6f3f2] text-[#115051] ring-[#cde5e4] dark:bg-[#132826] dark:text-[#9fd8d4] dark:ring-[#1f3d3b]",
  "bg-[#e8eff7] text-[#1d466d] ring-[#d0e0f0] dark:bg-[#15212f] dark:text-[#a9c6e6] dark:ring-[#223246]",
  "bg-[#eef2e8] text-[#355622] ring-[#dae5cd] dark:bg-[#1b2616] dark:text-[#b6d29f] dark:ring-[#2a3a22]",
  "bg-[#f5eee4] text-[#6d4517] ring-[#e8dac5] dark:bg-[#2a2016] dark:text-[#e3c39a] dark:ring-[#3d2f20]",
  "bg-[#f1ebf5] text-[#4f326b] ring-[#dfd3ea] dark:bg-[#231b2c] dark:text-[#cdb5e3] dark:ring-[#342842]",
  "bg-[#f6eaec] text-[#782c39] ring-[#ead2d7] dark:bg-[#2b1a1e] dark:text-[#e8b0ba] dark:ring-[#40262c]",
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
