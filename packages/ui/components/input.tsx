import type { ComponentProps } from "react";

// Shared hairline field surface for every text-like control.
export const fieldSurfaceClassName = "w-full rounded-control border border-control-border bg-surface text-ink shadow-[0_1px_1px_rgb(24_24_27/0.02)] "
  + "placeholder:text-muted/70 transition-[border-color,box-shadow,background-color] duration-(--duration-micro) ease-(--ease-out-quart) motion-reduce:transition-none "
  + "hover:border-border-strong focus:border-action focus:outline-none focus:ring-2 focus:ring-action/10 "
  + "aria-invalid:border-error aria-invalid:focus:ring-error/15 disabled:cursor-not-allowed disabled:opacity-60";

export const inputClassName = `${fieldSurfaceClassName} h-8 px-2.5 py-1 text-control`;

export const textareaClassName = `${fieldSurfaceClassName} min-h-20 px-3 py-2 text-body`;

export function Input({ className = "", ...props }: ComponentProps<"input">) {
  return <input {...props} className={`${inputClassName} ${className}`} />;
}
