import { useId, type ReactNode } from "react";
import { inlineRevealClassName } from "./motion";

type ControlProps = {
  id: string;
  "aria-describedby"?: string;
  "aria-invalid"?: true;
};

export function Field({ label, hideLabel = false, error, hint, children }: {
  label: string;
  /** Keeps the label for assistive technology only, for compact toolbars. */
  hideLabel?: boolean;
  error?: string;
  hint?: string;
  children: (props: ControlProps) => ReactNode;
}) {
  const id = useId();
  const errorId = `${id}-error`;
  const hintId = `${id}-hint`;
  return (
    <div className="grid gap-1.5">
      <label className={hideLabel ? "sr-only" : "font-medium"} htmlFor={id}>{label}</label>
      {children({
        id,
        "aria-describedby": error ? errorId : hint ? hintId : undefined,
        "aria-invalid": error ? true : undefined,
      })}
      {error
        ? <p id={errorId} role="alert" className={`text-caption text-error ${inlineRevealClassName}`}>{error}</p>
        : hint && <p id={hintId} className="text-caption text-muted">{hint}</p>}
    </div>
  );
}
