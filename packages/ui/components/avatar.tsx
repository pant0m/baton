import type { ReactNode } from "react";
import {
  AVATAR_PRESET_MAP, hashAvatarSeed, resolveDefaultAvatarPreset, SquadPawSvg,
} from "./avatar-presets";

export type AvatarKind = "agent" | "member" | "squad";
export type AvatarSize = "xs" | "sm" | "md" | "lg" | "xl";

// Cozy squad palettes (light / low-glare dark) for squad paw emblems.
const squadPalettes = [
  "bg-[#e6f3f2] text-[#115051] ring-[#cde5e4] dark:bg-[#132826] dark:text-[#9fd8d4] dark:ring-[#1f3d3b]",
  "bg-[#e8eff7] text-[#1d466d] ring-[#d0e0f0] dark:bg-[#15212f] dark:text-[#a9c6e6] dark:ring-[#223246]",
  "bg-[#eef2e8] text-[#355622] ring-[#dae5cd] dark:bg-[#1b2616] dark:text-[#b6d29f] dark:ring-[#2a3a22]",
  "bg-[#f5eee4] text-[#6d4517] ring-[#e8dac5] dark:bg-[#2a2016] dark:text-[#e3c39a] dark:ring-[#3d2f20]",
  "bg-[#f1ebf5] text-[#4f326b] ring-[#dfd3ea] dark:bg-[#231b2c] dark:text-[#cdb5e3] dark:ring-[#342842]",
  "bg-[#f6eaec] text-[#782c39] ring-[#ead2d7] dark:bg-[#2b1a1e] dark:text-[#e8b0ba] dark:ring-[#40262c]",
] as const;

const sizeClasses: Record<AvatarSize, string> = {
  xs: "size-5 text-[10px]",
  sm: "size-7 text-dense",
  md: "size-9 text-caption",
  lg: "size-11 text-body",
  xl: "size-16 text-title",
};

const shapeClasses: Record<AvatarKind, string> = {
  agent: "rounded-lg",
  member: "rounded-full",
  squad: "rounded-xl",
};

const SAFE_DATA_IMAGE_URL = /^data:image\/(?:png|jpeg|webp);base64,[A-Za-z0-9+/=]+$/u;

export function isSafeAvatarDataUrl(value: string | null | undefined): value is string {
  return typeof value === "string" && value.length <= 96_000 && SAFE_DATA_IMAGE_URL.test(value);
}

export function Avatar({
  name,
  kind = "agent",
  size = "md",
  avatar,
  seed,
  isChiefOfStaff = false,
  badge,
  className = "",
}: {
  name: string;
  kind?: AvatarKind;
  size?: AvatarSize;
  avatar?: string | null;
  seed?: string;
  isChiefOfStaff?: boolean;
  badge?: ReactNode;
  className?: string;
}) {
  const trimmedAvatar = avatar?.trim() ?? "";
  const customImage = isSafeAvatarDataUrl(trimmedAvatar) ? trimmedAvatar : null;
  const explicitPreset = !customImage && trimmedAvatar ? AVATAR_PRESET_MAP.get(trimmedAvatar) : undefined;
  const resolvedPreset = explicitPreset ?? (kind === "squad" ? undefined : resolveDefaultAvatarPreset({
    name,
    kind,
    seed,
    isChiefOfStaff,
  }));
  const squadPalette = squadPalettes[hashAvatarSeed(`squad:${seed || name}`) % squadPalettes.length]!;
  const containerSurface = customImage
    ? "bg-surface-subtle ring-divider"
    : resolvedPreset
      ? resolvedPreset.surfaceClass
      : squadPalette;

  return (
    <span
      className={`relative inline-flex shrink-0 select-none ${className}`}
      aria-hidden="true"
      data-avatar-source={customImage ? "custom" : resolvedPreset ? "preset" : "squad"}
      data-avatar-preset={resolvedPreset?.id}
    >
      <span
        className={`inline-flex items-center justify-center overflow-hidden font-semibold ring-1 ring-inset ${sizeClasses[size]} ${shapeClasses[kind]} ${containerSurface}`}
      >
        {customImage ? (
          <img src={customImage} alt="" className="size-full object-cover" draggable={false} />
        ) : resolvedPreset ? (
          resolvedPreset.render()
        ) : (
          <SquadPawSvg />
        )}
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
  avatar?: string | null;
  seed?: string;
  isChiefOfStaff?: boolean;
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
        <Avatar
          key={item.key}
          name={item.name}
          kind={item.kind}
          avatar={item.avatar}
          seed={item.seed ?? item.key}
          isChiefOfStaff={item.isChiefOfStaff}
          size={size}
          className="ring-2 ring-surface"
        />
      ))}
      {overflow > 0 && (
        <span className={`inline-flex items-center justify-center rounded-full bg-surface-subtle font-medium text-muted ring-2 ring-surface tabular-nums ${sizeClasses[size]}`}>
          +{overflow}
        </span>
      )}
    </div>
  );
}
