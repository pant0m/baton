import { useLayoutEffect, useRef, type ReactNode, type RefObject } from "react";

export function MentionHighlight({ text, ranges, input, children }: {
  text: string;
  ranges: readonly { start: number; end: number }[];
  input: RefObject<HTMLTextAreaElement | null>;
  children: ReactNode;
}) {
  const mirror = useRef<HTMLDivElement>(null);
  const active = ranges.length > 0;
  useLayoutEffect(() => {
    const field = input.current;
    const layer = mirror.current;
    if (!field || !layer) return;
    const scroll = () => {
      layer.scrollTop = field.scrollTop;
      layer.scrollLeft = field.scrollLeft;
    };
    const sync = () => {
      const style = getComputedStyle(field);
      for (const property of ["font-family", "font-size", "font-weight", "line-height", "letter-spacing",
        "padding-top", "padding-right", "padding-bottom", "padding-left", "text-align", "tab-size", "direction"]) {
        layer.style.setProperty(property, style.getPropertyValue(property));
      }
      layer.style.top = field.clientTop + "px";
      layer.style.left = field.clientLeft + "px";
      layer.style.width = field.clientWidth + "px";
      layer.style.height = field.clientHeight + "px";
      scroll();
    };
    sync();
    const observer = typeof ResizeObserver === "undefined" ? undefined : new ResizeObserver(sync);
    observer?.observe(field);
    field.addEventListener("scroll", scroll);
    return () => {
      observer?.disconnect();
      field.removeEventListener("scroll", scroll);
    };
  }, [input, active, text]);
  let from = 0;
  return <div className={`relative min-w-0 [&>textarea]:block ${active
    ? "[&>textarea]:relative [&>textarea]:bg-transparent! [&>textarea]:text-transparent! [&>textarea]:caret-ink" : ""}`}>
    {active && <div aria-hidden="true" ref={mirror} className="pointer-events-none absolute overflow-hidden whitespace-pre-wrap wrap-break-word text-ink">
      {ranges.map(({ start, end }) => {
        const plain = text.slice(from, start);
        from = end;
        return <span key={start}>{plain}<mark className="rounded-sm bg-info-surface text-info-ink">{text.slice(start, end)}</mark></span>;
      })}{text.slice(from)}{"\u200b"}
    </div>}
    {children}
  </div>;
}
