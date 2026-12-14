import { cloneElement, useEffect, useId, useRef, useState, type ReactElement, type ReactNode } from "react";

const alignClassNames = {
  start: "left-0",
  center: "left-1/2 -translate-x-1/2",
  end: "right-0",
} as const;

/**
 * A short hint above its trigger, e.g. a keyboard shortcut. A pointer resting on the trigger opens it after
 * `delayMs` so passing over does not flash it; keyboard focus opens it at once. While open it describes the
 * trigger, which keeps its own accessible name. Escape, leaving and pressing the trigger close it.
 */
export function Tooltip({ content, children, align = "center", delayMs = 500 }: {
  content: ReactNode;
  children: ReactElement<{ "aria-describedby"?: string }>;
  align?: keyof typeof alignClassNames;
  delayMs?: number;
}) {
  const id = useId();
  const [open, setOpen] = useState(false);
  const timer = useRef<number | undefined>(undefined);
  // Focus that follows a press comes from the pointer, which already saw the trigger.
  const pressed = useRef(false);
  useEffect(() => () => window.clearTimeout(timer.current), []);

  function show(delay: number) {
    window.clearTimeout(timer.current);
    if (delay > 0) timer.current = window.setTimeout(() => setOpen(true), delay);
    else setOpen(true);
  }

  function hide() {
    window.clearTimeout(timer.current);
    setOpen(false);
  }

  const describedBy = [children.props["aria-describedby"], open ? id : undefined].filter(Boolean).join(" ") || undefined;
  return (
    <span className="relative inline-flex"
      onPointerEnter={() => show(delayMs)}
      onPointerLeave={hide}
      onPointerDown={() => {
        pressed.current = true;
        hide();
      }}
      onFocus={() => {
        if (!pressed.current) show(0);
        pressed.current = false;
      }}
      onBlur={() => {
        pressed.current = false;
        hide();
      }}
      onKeyDown={event => {
        if (event.key === "Escape" && open) {
          event.stopPropagation();
          hide();
        }
      }}>
      {cloneElement(children, { "aria-describedby": describedBy })}
      {open && (
        <span role="tooltip" id={id}
          className={`pointer-events-none absolute bottom-full z-30 mb-1.5 w-max max-w-64 origin-bottom rounded-control border border-divider bg-surface px-2 py-1 text-caption font-normal text-ink shadow-(--shadow-popover) transition-[opacity,transform,translate,scale] duration-(--duration-micro) ease-(--ease-out-quart) starting:translate-y-0.5 starting:scale-[0.98] starting:opacity-0 motion-reduce:transition-none ${alignClassNames[align]}`}>
          {content}
        </span>
      )}
    </span>
  );
}
