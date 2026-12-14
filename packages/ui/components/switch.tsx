import type { ComponentProps } from "react";

export type SwitchSize = "sm" | "md";

export type SwitchProps = Omit<ComponentProps<"input">, "type" | "size" | "onChange"> & {
  checked: boolean;
  onChange: (checked: boolean) => void;
  size?: SwitchSize;
};

const trackSizes: Record<SwitchSize, string> = {
  sm: "h-4.5 w-8 p-0.5",
  md: "h-5 w-9 p-0.5",
};

const thumbSizes: Record<SwitchSize, { base: string; on: string; off: string }> = {
  sm: {
    base: "h-3.5 w-3.5 group-has-[input:enabled:active]/switch:w-4",
    on: "translate-x-3.5 group-has-[input:enabled:active]/switch:translate-x-3",
    off: "translate-x-0",
  },
  md: {
    base: "h-3.5 w-3.5 group-has-[input:enabled:active]/switch:w-4",
    on: "translate-x-4 group-has-[input:enabled:active]/switch:translate-x-3.5",
    off: "translate-x-0",
  },
};

/**
 * Accessible toggle switch (`role="switch"`) with high-contrast semantic tokens in both
 * light and dark themes, tactile thumb stretch on press, and reduced-motion compliance.
 */
export function Switch({
  checked,
  disabled,
  size = "md",
  className = "",
  onChange,
  ...props
}: SwitchProps) {
  const thumb = thumbSizes[size];
  return (
    <span
      className={`group/switch relative inline-flex shrink-0 items-center ${
        disabled ? "cursor-not-allowed opacity-55" : "cursor-pointer"
      } ${className}`}
    >
      <input
        {...props}
        type="checkbox"
        role="switch"
        aria-checked={checked}
        checked={checked}
        disabled={disabled}
        onChange={event => onChange(event.currentTarget.checked)}
        className="peer absolute inset-0 z-10 m-0 size-full cursor-pointer opacity-0 disabled:cursor-not-allowed"
      />
      <span
        aria-hidden="true"
        className={`flex items-center rounded-full border transition-colors duration-(--duration-sheet) ease-(--ease-sheet) motion-reduce:transition-none peer-focus-visible:outline-2 peer-focus-visible:outline-offset-2 peer-focus-visible:outline-action ${
          trackSizes[size]
        } ${
          checked
            ? "border-action bg-action"
            : "border-control-border bg-surface-subtle peer-enabled:hover:border-border-strong"
        }`}
      >
        <span
          className={`rounded-full shadow-xs transition-[transform,translate,width,background-color] duration-(--duration-sheet) ease-(--ease-sheet) motion-reduce:transition-none ${
            thumb.base
          } ${
            checked
              ? `${thumb.on} bg-on-action`
              : `${thumb.off} bg-ink/55`
          }`}
        />
      </span>
    </span>
  );
}
