"use client";

import type { ThemePreference } from "@baton/core";
import { Badge, MonitorIcon, MoonIcon, SunIcon } from "@baton/ui";
import { useRef, type KeyboardEvent, type ReactNode } from "react";
import { t, type MessageKey } from "../i18n";
import { useTheme } from "../platform/theme-provider";

export const themeOptions = [
  { value: "light", label: "themeLight", icon: SunIcon },
  { value: "dark", label: "themeDark", icon: MoonIcon },
  { value: "system", label: "themeSystem", icon: MonitorIcon },
] as const satisfies readonly {
  value: ThemePreference;
  label: MessageKey;
  icon: () => ReactNode;
}[];

// Previews paint fixed colors so each card shows its own palette regardless of the active theme.
const previewTones = {
  light: {
    frame: "bg-[#fafafa]", rail: "border-[#e4e4e7] bg-[#f4f4f5]", card: "border-[#e4e4e7] bg-[#ffffff]",
    line: "bg-[#e4e4e7]", strong: "bg-[#27272a]", accent: "bg-[#6366f1]",
  },
  dark: {
    frame: "bg-[#09090b]", rail: "border-[#27272a] bg-[#111113]", card: "border-[#27272a] bg-[#1c1c1f]",
    line: "bg-[#3f3f46]", strong: "bg-[#e4e4e7]", accent: "bg-[#a5b4fc]",
  },
} as const;

function MiniWindow({ tone, className = "" }: { tone: keyof typeof previewTones; className?: string }) {
  const c = previewTones[tone];
  return (
    <div className={`absolute inset-0 flex ${c.frame} ${className}`}>
      <div className={`flex w-[30%] flex-col gap-1.5 border-r px-2 py-2.5 ${c.rail}`}>
        <span className={`h-1.5 w-3/5 rounded-full ${c.strong}`} />
        <span className={`mt-1.5 h-1 w-full rounded-full ${c.accent}`} />
        <span className={`h-1 w-4/5 rounded-full ${c.line}`} />
        <span className={`h-1 w-11/12 rounded-full ${c.line}`} />
        <span className={`h-1 w-2/3 rounded-full ${c.line}`} />
      </div>
      <div className="flex flex-1 flex-col gap-2 px-2.5 py-2.5">
        <span className={`h-1.5 w-2/5 rounded-full ${c.strong}`} />
        <div className={`grid flex-1 content-start gap-1.5 rounded-[5px] border p-2 ${c.card}`}>
          <span className={`h-1 w-4/5 rounded-full ${c.line}`} />
          <span className={`h-1 w-3/5 rounded-full ${c.line}`} />
          <span className={`h-1 w-2/3 rounded-full ${c.line}`} />
        </div>
      </div>
    </div>
  );
}

function ThemePreview({ value }: { value: ThemePreference }) {
  return (
    <div aria-hidden="true" className="relative aspect-[16/10] overflow-hidden rounded-[0.4375rem] border border-divider">
      {value === "system" ? (
        <>
          <MiniWindow tone="light" />
          <MiniWindow tone="dark" className="[clip-path:polygon(100%_0,100%_100%,0_100%)]" />
        </>
      ) : <MiniWindow tone={value} />}
    </div>
  );
}

export function AppearancePage() {
  const { theme, setTheme } = useTheme();
  const optionRefs = useRef<(HTMLButtonElement | null)[]>([]);

  function onKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    const step = { ArrowRight: 1, ArrowDown: 1, ArrowLeft: -1, ArrowUp: -1 }[event.key];
    if (step === undefined) return;
    event.preventDefault();
    const current = themeOptions.findIndex(option => option.value === theme);
    const next = (current + step + themeOptions.length) % themeOptions.length;
    setTheme(themeOptions[next]!.value);
    optionRefs.current[next]?.focus();
  }

  return (
    <section className="grid gap-5">
      <header className="grid gap-1">
        <h1 className="text-title font-semibold tracking-tight">{t("appearance")}</h1>
        <p className="text-[13.5px] text-muted">{t("appearanceIntro")}</p>
      </header>
      <div className="grid gap-4 rounded-panel border border-divider bg-surface p-4 shadow-(--shadow-card) sm:p-5">
        <h2 className="text-[14.5px] font-semibold">{t("appearanceTheme")}</h2>
        <div role="radiogroup" aria-label={t("appearanceTheme")} onKeyDown={onKeyDown} className="grid gap-3 sm:grid-cols-3">
          {themeOptions.map(({ value, label, icon: Glyph }, index) => {
            const selected = value === theme;
            return (
              <button key={value} ref={node => { optionRefs.current[index] = node; }}
                type="button" role="radio" aria-checked={selected} tabIndex={selected ? 0 : -1}
                onClick={() => setTheme(value)}
                className={`grid gap-3 rounded-control border p-2.5 text-left transition-[border-color,background-color,box-shadow] duration-(--duration-micro) ease-(--ease-out-quart) focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action ${
                  selected ? "border-action bg-info-surface/20 ring-1 ring-action" : "border-divider bg-surface-subtle/35 hover:border-border-strong hover:bg-surface-subtle/60"
                }`}>
                <ThemePreview value={value} />
                <span className="flex items-center gap-2 px-1 pb-0.5">
                  <span className={selected ? "text-ink" : "text-muted"}><Glyph /></span>
                  <span className="text-[13.5px] font-medium">{t(label)}</span>
                  {selected && <Badge tone="neutral" className="ml-auto">{t("appearanceActive")}</Badge>}
                </span>
              </button>
            );
          })}
        </div>
      </div>
    </section>
  );
}
