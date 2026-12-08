import { Icon, IconButton } from "@baton/ui";
import { useEffect, useRef, useState, type ReactNode } from "react";
import { t } from "../i18n";

export function BoardScrollContainer({ layoutKey, children }: { layoutKey: string; children: ReactNode }) {
  const scrollerRef = useRef<HTMLDivElement>(null);
  const [scrollState, setScrollState] = useState({ left: false, right: false });

  useEffect(() => {
    const el = scrollerRef.current;
    if (!el) return;
    const update = () => {
      const left = el.scrollLeft > 2;
      const right = el.scrollLeft + el.clientWidth < el.scrollWidth - 2;
      setScrollState(previous => (previous.left === left && previous.right === right ? previous : { left, right }));
    };
    update();
    el.addEventListener("scroll", update, { passive: true });
    window.addEventListener("resize", update);
    const observer = typeof ResizeObserver !== "undefined" ? new ResizeObserver(update) : null;
    observer?.observe(el);
    for (const child of Array.from(el.children)) observer?.observe(child);
    return () => {
      el.removeEventListener("scroll", update);
      window.removeEventListener("resize", update);
      observer?.disconnect();
    };
  }, [layoutKey]);

  function scrollByDirection(direction: -1 | 1) {
    const el = scrollerRef.current;
    if (!el) return;
    const step = Math.max(280, Math.round(el.clientWidth * 0.65));
    if (typeof el.scrollBy === "function") {
      el.scrollBy({ left: direction * step, behavior: "smooth" });
    } else {
      el.scrollLeft += direction * step;
    }
  }

  return (
    <div className="relative min-w-0">
      {/* The inline scroll padding keeps a card scrolled into view by the keyboard clear of the edge fades and scroll buttons. */}
      <div ref={scrollerRef} data-board-scroller className="grid min-w-0 scroll-px-12 content-start gap-4 overflow-x-auto pb-2">
        {children}
      </div>
      {scrollState.left && (
        <>
          <div
            aria-hidden="true"
            className="pointer-events-none absolute inset-y-0 left-0 z-10 w-10 bg-linear-to-r from-canvas via-canvas/75 to-transparent"
          />
          <IconButton
            variant="secondary"
            size="sm"
            aria-label={t("issueBoardScrollLeft")}
            title={t("issueBoardScrollLeft")}
            onClick={() => scrollByDirection(-1)}
            className="absolute top-3 left-1.5 z-20 rounded-full! shadow-(--shadow-popover)"
          >
            <Icon className="size-3.5 shrink-0"><path d="m15 18-6-6 6-6" /></Icon>
          </IconButton>
        </>
      )}
      {scrollState.right && (
        <>
          <div
            aria-hidden="true"
            className="pointer-events-none absolute inset-y-0 right-0 z-10 w-10 bg-linear-to-l from-canvas via-canvas/75 to-transparent"
          />
          <IconButton
            variant="secondary"
            size="sm"
            aria-label={t("issueBoardScrollRight")}
            title={t("issueBoardScrollRight")}
            onClick={() => scrollByDirection(1)}
            className="absolute top-3 right-1.5 z-20 rounded-full! shadow-(--shadow-popover)"
          >
            <Icon className="size-3.5 shrink-0"><path d="m9 18 6-6-6-6" /></Icon>
          </IconButton>
        </>
      )}
    </div>
  );
}
