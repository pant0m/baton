import type { ComponentProps } from "react";

export const inputClassName = "min-h-10 w-full rounded-control border border-control bg-surface px-3 py-2 text-body text-ink aria-invalid:border-error disabled:opacity-60";

export function Input({ className = "", ...props }: ComponentProps<"input">) {
  return <input {...props} className={`${inputClassName} ${className}`} />;
}
