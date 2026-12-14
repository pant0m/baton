import type { ComponentProps } from "react";
import { inputClassName, textareaClassName } from "./input";

export function Select({ className = "", ...props }: ComponentProps<"select">) {
  return <select {...props} className={`${inputClassName} ${className}`} />;
}

export function Textarea({ className = "", ...props }: ComponentProps<"textarea">) {
  return <textarea rows={3} {...props} className={`${textareaClassName} ${className}`} />;
}

export function Checkbox(props: Omit<ComponentProps<"input">, "type">) {
  return <input {...props} type="checkbox" className="size-4 shrink-0 cursor-pointer rounded-[0.25rem] accent-action transition-transform duration-(--duration-micro) ease-(--ease-out-quart) enabled:active:scale-90 motion-reduce:transition-none disabled:cursor-not-allowed disabled:opacity-60" />;
}
