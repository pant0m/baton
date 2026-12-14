import { useCallback, useEffect, useRef, useState, type ComponentProps } from "react";
import { Button, type ButtonSize, type ButtonVariant } from "./button";
import { CheckIcon, CopyIcon } from "./icons";

export type CopyStatus = "idle" | "copied" | "failed";

/**
 * Writes text to the clipboard and reports the outcome. The status returns to "idle" after `resetMs`;
 * pass `null` to keep it until `reset()` or the next copy. Only the latest copy updates the status.
 */
export function useCopy(resetMs: number | null = 2000): {
  status: CopyStatus;
  copy: (text: string) => Promise<boolean>;
  reset: () => void;
} {
  const [status, setStatus] = useState<CopyStatus>("idle");
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);
  const latest = useRef(0);
  const mounted = useRef(false);

  const clearTimer = useCallback(() => {
    if (timer.current !== undefined) clearTimeout(timer.current);
    timer.current = undefined;
  }, []);

  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
      clearTimer();
    };
  }, [clearTimer]);

  const reset = useCallback(() => {
    latest.current += 1;
    clearTimer();
    setStatus("idle");
  }, [clearTimer]);

  const copy = useCallback(async (text: string) => {
    const call = ++latest.current;
    let copied: boolean;
    try {
      await navigator.clipboard.writeText(text);
      copied = true;
    } catch {
      copied = false;
    }
    if (mounted.current && call === latest.current) {
      clearTimer();
      setStatus(copied ? "copied" : "failed");
      if (resetMs !== null) {
        timer.current = setTimeout(() => {
          timer.current = undefined;
          setStatus("idle");
        }, resetMs);
      }
    }
    return copied;
  }, [clearTimer, resetMs]);

  return { status, copy, reset };
}

type CopyButtonProps = Omit<ComponentProps<"button">, "value" | "children" | "onClick"> & {
  /** The text to copy, or a function that reads it at click time. */
  value: string | (() => string);
  copyLabel: string;
  copiedLabel: string;
  /** Shown after a failed write; defaults to `copyLabel`. */
  failedLabel?: string;
  resetMs?: number | null;
  variant?: ButtonVariant;
  size?: ButtonSize;
  /** Show only the icon; the label stays available as the accessible name and tooltip. */
  iconOnly?: boolean;
  onCopied?: () => void;
};

export function CopyButton({
  value, copyLabel, copiedLabel, failedLabel, resetMs = 2000, variant = "ghost", size = "sm", iconOnly = false,
  className = "", onCopied, ...props
}: CopyButtonProps) {
  const { status, copy } = useCopy(resetMs);
  const label = status === "copied" ? copiedLabel : status === "failed" ? failedLabel ?? copyLabel : copyLabel;

  return (
    <>
      <Button {...props} variant={variant} size={size} className={className}
        aria-label={iconOnly ? label : props["aria-label"]} title={iconOnly ? label : props.title}
        onClick={() => {
          void copy(typeof value === "function" ? value() : value).then(copied => { if (copied) onCopied?.(); });
        }}>
        <span
          key={status === "copied" ? "copied" : "copy"}
          className={`inline-flex shrink-0 items-center justify-center transition-[transform,scale,opacity] duration-(--duration-micro) ease-(--ease-out-quart) starting:scale-75 starting:opacity-0 motion-reduce:transition-none ${
            status === "copied" ? "text-success-ink" : ""
          }`}
        >
          {status === "copied" ? <CheckIcon /> : <CopyIcon />}
        </span>
        {!iconOnly && <span>{label}</span>}
      </Button>
      {/* An icon-only button changes only its accessible name, which screen readers do not announce. */}
      {iconOnly && <span role="status" className="sr-only">
        {status === "copied" ? copiedLabel : status === "failed" ? failedLabel ?? "" : ""}
      </span>}
    </>
  );
}
