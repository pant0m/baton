/**
 * Shared state-transition classes and reduced-motion helpers.
 *
 * Native `<dialog>` roots must never use `transform`, `filter`, or `contain`
 * because fixed-position menus and pickers inside dialogs rely on the viewport
 * as their containing block. Opacity transitions are safe on `<dialog>`.
 */
export const dialogMotionClassName =
  "transition-opacity duration-(--duration-overlay) ease-(--ease-out-quart) starting:opacity-0 "
  + "backdrop:transition-opacity backdrop:duration-(--duration-overlay) backdrop:ease-(--ease-out-quart) backdrop:starting:opacity-0 "
  + "motion-reduce:transition-none backdrop:motion-reduce:transition-none";

/** Origin-aware `@starting-style` entrance for anchored menus, combobox lists, and popovers. */
export function popoverEnterClassName(options?: { origin?: string; above?: boolean }): string {
  const origin = options?.origin ?? "";
  const offset = options?.above ? "starting:translate-y-1" : "starting:-translate-y-1";
  return `${origin} transition-[opacity,transform,translate,scale] duration-(--duration-overlay) ease-(--ease-out-expo) starting:opacity-0 starting:scale-[0.97] ${offset} motion-reduce:transition-none`.trim();
}

/** Bottom-anchored floating bars (batch selection, inbox triage, undo strips). */
export const floatingBarEnterClassName =
  "transition-[opacity,transform,translate] duration-(--duration-overlay) ease-(--ease-out-expo) "
  + "starting:opacity-0 starting:translate-y-2 motion-reduce:transition-none";

/** Top status banners and ephemeral confirmation pills. */
export const topBannerEnterClassName =
  "transition-[opacity,transform,translate] duration-(--duration-micro) ease-(--ease-out-quart) "
  + "starting:opacity-0 starting:-translate-y-1 motion-reduce:transition-none";

/** Inline alerts, validation messages, and callouts appearing in flow. */
export const inlineRevealClassName =
  "transition-[opacity,transform,translate] duration-(--duration-micro) ease-(--ease-out-quart) "
  + "starting:opacity-0 starting:-translate-y-0.5 motion-reduce:transition-none";

export function prefersReducedMotion(): boolean {
  return typeof window !== "undefined" && window.matchMedia?.("(prefers-reduced-motion: reduce)")?.matches === true;
}
