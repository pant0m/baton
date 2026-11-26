import type { ComponentProps } from "react";
import { inputClassName } from "./input";

export function Select({ className = "", ...props }: ComponentProps<"select">) {
  return <select {...props} className={`${inputClassName} ${className}`} />;
}

export function Textarea({ className = "", ...props }: ComponentProps<"textarea">) {
  return <textarea rows={3} {...props} className={`${inputClassName} ${className}`} />;
}

export function Checkbox(props: Omit<ComponentProps<"input">, "type">) {
  return <input {...props} type="checkbox" className="size-4 shrink-0 accent-action disabled:opacity-60" />;
}
