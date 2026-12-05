"use client";

import {
  Avatar, AVATAR_PRESET_MAP, AVATAR_PRESETS, Button, Callout, isSafeAvatarDataUrl, resolveDefaultAvatarPreset,
  type AvatarKind, type AvatarPreset, type AvatarPresetId, type AvatarStyle,
} from "@baton/ui";
import { useRef, useState, type ChangeEvent } from "react";
import { t, type MessageKey } from "../i18n";

const MAX_UPLOAD_FILE_BYTES = 5 * 1024 * 1024;
const MAX_ENCODED_DATA_URL_BYTES = 48 * 1024;
const ALLOWED_IMAGE_TYPES = new Set(["image/png", "image/jpeg", "image/webp"]);

const presetLabelKeys: Record<AvatarPresetId, MessageKey> = {
  "preset:chief-fox": "avatarPresetChiefFox",
  "preset:animal-fox": "avatarPresetAnimalFox",
  "preset:animal-cat": "avatarPresetAnimalCat",
  "preset:animal-shiba": "avatarPresetAnimalShiba",
  "preset:animal-panda": "avatarPresetAnimalPanda",
  "preset:animal-owl": "avatarPresetAnimalOwl",
  "preset:animal-rabbit": "avatarPresetAnimalRabbit",
  "preset:animal-capybara": "avatarPresetAnimalCapybara",
  "preset:animal-penguin": "avatarPresetAnimalPenguin",
  "preset:animal-bear": "avatarPresetAnimalBear",
  "preset:animal-koala": "avatarPresetAnimalKoala",
  "preset:animal-frog": "avatarPresetAnimalFrog",
  "preset:animal-otter": "avatarPresetAnimalOtter",
  "preset:pixel-fox": "avatarPresetPixelFox",
  "preset:pixel-cat": "avatarPresetPixelCat",
  "preset:pixel-shiba": "avatarPresetPixelShiba",
  "preset:pixel-panda": "avatarPresetPixelPanda",
  "preset:pixel-owl": "avatarPresetPixelOwl",
  "preset:pixel-rabbit": "avatarPresetPixelRabbit",
  "preset:pixel-frog": "avatarPresetPixelFrog",
  "preset:pixel-penguin": "avatarPresetPixelPenguin",
};

function decodedBase64Bytes(dataUrl: string): number {
  const comma = dataUrl.indexOf(",");
  if (comma < 0) return Number.POSITIVE_INFINITY;
  const b64 = dataUrl.slice(comma + 1);
  const padding = b64.endsWith("==") ? 2 : b64.endsWith("=") ? 1 : 0;
  return Math.floor((b64.length * 3) / 4) - padding;
}

function loadImageFromFile(file: File): Promise<HTMLImageElement> {
  return new Promise((resolve, reject) => {
    const objectUrl = URL.createObjectURL(file);
    const img = new Image();
    img.onload = () => {
      URL.revokeObjectURL(objectUrl);
      resolve(img);
    };
    img.onerror = () => {
      URL.revokeObjectURL(objectUrl);
      reject(new Error("decode failed"));
    };
    img.src = objectUrl;
  });
}

function renderCroppedAvatar(img: HTMLImageElement, size: number, mime: string, quality?: number): string | null {
  const canvas = document.createElement("canvas");
  canvas.width = size;
  canvas.height = size;
  const ctx = canvas.getContext("2d");
  if (!ctx) return null;
  const srcWidth = img.naturalWidth || img.width;
  const srcHeight = img.naturalHeight || img.height;
  if (!srcWidth || !srcHeight) return null;
  const side = Math.min(srcWidth, srcHeight);
  const sx = Math.floor((srcWidth - side) / 2);
  const sy = Math.floor((srcHeight - side) / 2);
  ctx.clearRect(0, 0, size, size);
  ctx.drawImage(img, sx, sy, side, side, 0, 0, size, size);
  const encoded = canvas.toDataURL(mime, quality);
  if (!isSafeAvatarDataUrl(encoded)) return null;
  return encoded;
}

export async function encodeAvatarImageFile(file: File): Promise<{ dataUrl: string } | { error: string }> {
  if (!ALLOWED_IMAGE_TYPES.has(file.type)) {
    return { error: t("avatarUploadUnsupported") };
  }
  if (file.size > MAX_UPLOAD_FILE_BYTES) {
    return { error: t("avatarUploadTooLarge") };
  }
  try {
    const img = await loadImageFromFile(file);
    const attempts: readonly [number, string, number | undefined][] = [
      [128, "image/webp", 0.86],
      [128, "image/jpeg", 0.84],
      [128, "image/png", undefined],
      [96, "image/jpeg", 0.76],
    ];
    for (const [size, mime, quality] of attempts) {
      const encoded = renderCroppedAvatar(img, size, mime, quality);
      if (encoded && decodedBase64Bytes(encoded) <= MAX_ENCODED_DATA_URL_BYTES) {
        return { dataUrl: encoded };
      }
    }
    return { error: t("avatarUploadFailed") };
  } catch {
    return { error: t("avatarUploadFailed") };
  }
}

export function avatarPresetLabel(id: AvatarPresetId): string {
  return t(presetLabelKeys[id]);
}

function initialStyleFor(value: string): AvatarStyle {
  const preset = AVATAR_PRESET_MAP.get(value);
  return preset?.style ?? "flat";
}

function presetsFor(style: AvatarStyle, includeChief: boolean): readonly AvatarPreset[] {
  return AVATAR_PRESETS.filter(preset => {
    if (preset.style !== style) return false;
    if (preset.chiefOnly && !includeChief) return false;
    return true;
  });
}

export function AvatarPicker({
  kind,
  value,
  name,
  seed,
  isChiefOfStaff = false,
  disabled = false,
  error,
  onChange,
}: {
  kind: Exclude<AvatarKind, "squad">;
  value: string;
  name: string;
  seed?: string;
  isChiefOfStaff?: boolean;
  disabled?: boolean;
  error?: string;
  onChange: (nextAvatar: string) => void;
}) {
  const fileInputRef = useRef<HTMLInputElement>(null);
  const [style, setStyle] = useState<AvatarStyle>(() => initialStyleFor(value));
  const [uploadError, setUploadError] = useState<string>();
  const [encoding, setEncoding] = useState(false);

  const trimmedValue = value.trim();
  const isCustom = isSafeAvatarDataUrl(trimmedValue);
  const selectedPreset = !isCustom && trimmedValue ? AVATAR_PRESET_MAP.get(trimmedValue) : undefined;
  const fallbackPreset = resolveDefaultAvatarPreset({ name, kind, seed, isChiefOfStaff });
  const visiblePresets = presetsFor(style, kind === "agent" || isChiefOfStaff);
  const displayError = uploadError ?? error;

  const summary = isCustom
    ? t("avatarCustomSummary")
    : selectedPreset
      ? t("avatarPresetSummary", { label: avatarPresetLabel(selectedPreset.id) })
      : t("avatarAutoSummary", { label: avatarPresetLabel(fallbackPreset.id) });

  async function handleFileChange(event: ChangeEvent<HTMLInputElement>) {
    const file = event.currentTarget.files?.[0];
    event.currentTarget.value = "";
    if (!file) return;
    setUploadError(undefined);
    setEncoding(true);
    try {
      const result = await encodeAvatarImageFile(file);
      if ("error" in result) {
        setUploadError(result.error);
      } else {
        onChange(result.dataUrl);
      }
    } finally {
      setEncoding(false);
    }
  }

  return (
    <div className="grid gap-3 rounded-control border border-divider bg-canvas/60 p-3.5">
      <div className="flex flex-wrap items-center gap-3.5">
        <Avatar
          kind={kind}
          size="xl"
          name={name || "?"}
          avatar={trimmedValue}
          seed={seed}
          isChiefOfStaff={isChiefOfStaff}
        />
        <div className="grid min-w-0 flex-1 gap-1.5">
          <div className="flex flex-wrap items-center gap-2">
            <span className="font-medium text-ink">{t("avatarFieldLabel")}</span>
            <span className="text-caption text-muted">{summary}</span>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <input
              ref={fileInputRef}
              type="file"
              accept="image/png,image/jpeg,image/webp"
              className="sr-only"
              aria-label={t("avatarUpload")}
              tabIndex={-1}
              disabled={disabled || encoding}
              onChange={event => { void handleFileChange(event); }}
            />
            <Button
              size="sm"
              variant="secondary"
              loading={encoding}
              disabled={disabled}
              onClick={() => fileInputRef.current?.click()}
            >
              {t("avatarUpload")}
            </Button>
            {trimmedValue !== "" && (
              <Button
                size="sm"
                variant="ghost"
                disabled={disabled || encoding}
                onClick={() => {
                  setUploadError(undefined);
                  onChange("");
                }}
              >
                {t("avatarResetDefault")}
              </Button>
            )}
          </div>
          <p className="text-caption text-muted">{t("avatarUploadHint")}</p>
        </div>
      </div>

      <div className="grid gap-2 border-t border-divider/80 pt-3">
        <div role="group" aria-label={t("avatarStyleTabsLabel")} className="flex flex-wrap gap-1.5">
          {(["flat", "pixel"] as const).map(tab => (
            <Button
              key={tab}
              size="sm"
              variant={style === tab ? "primary" : "ghost"}
              aria-pressed={style === tab}
              disabled={disabled}
              onClick={() => setStyle(tab)}
            >
              {t(tab === "flat" ? "avatarStyleFlat" : "avatarStylePixel")}
            </Button>
          ))}
        </div>

        <div
          role="group"
          aria-label={t("avatarPresetGridLabel")}
          className="grid grid-cols-6 gap-1.5 sm:grid-cols-8"
        >
          {visiblePresets.map(preset => {
            const label = avatarPresetLabel(preset.id);
            const active = selectedPreset?.id === preset.id;
            return (
              <button
                key={preset.id}
                type="button"
                title={label}
                aria-label={label}
                aria-pressed={active}
                disabled={disabled}
                onClick={() => {
                  setUploadError(undefined);
                  onChange(preset.id);
                }}
                className={`flex flex-col items-center justify-center gap-1 rounded-control border p-1.5 transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action disabled:pointer-events-none disabled:opacity-50 ${
                  active
                    ? "border-action bg-info-surface/60 ring-1 ring-action"
                    : "border-transparent bg-surface hover:border-border-strong"
                }`}
              >
                <Avatar kind={kind} size="md" name={label} avatar={preset.id} />
                <span className="max-w-full truncate text-[10.5px] leading-tight text-muted">{label}</span>
              </button>
            );
          })}
        </div>
      </div>

      {displayError && <Callout tone="warning" role="alert">{displayError}</Callout>}
    </div>
  );
}
