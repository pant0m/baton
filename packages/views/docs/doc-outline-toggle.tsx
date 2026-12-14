"use client";

import { extractDocOutline, type DocOutlineHeading } from "@baton/core";
import { Badge, Button, Icon, popoverEnterClassName, prefersReducedMotion } from "@baton/ui";
import { useEffect, useMemo, useRef, useState } from "react";
import { t } from "../i18n";

function OutlineGlyph() {
  return (
    <Icon className="size-3.5 shrink-0">
      <path d="M4 6h16M4 12h12M4 18h9" />
    </Icon>
  );
}

function scrollToOutlineHeading(heading: DocOutlineHeading, indexInDoc: number) {
  const behavior: ScrollBehavior = prefersReducedMotion() ? "auto" : "smooth";
  const byId = document.getElementById(`doc-heading-${heading.slug}`);
  if (byId) {
    byId.scrollIntoView?.({ behavior, block: "start" });
    return;
  }
  const headings = Array.from(
    document.querySelectorAll<HTMLElement>("article :is(h1,h2,h3,h4,h5,h6)"),
  );
  const direct = headings[indexInDoc];
  if (direct && direct.textContent?.trim() === heading.text) {
    direct.scrollIntoView?.({ behavior, block: "start" });
    return;
  }
  const byText = headings.find((el) => el.textContent?.trim() === heading.text);
  byText?.scrollIntoView?.({ behavior, block: "start" });
}

export function DocOutlineToggle({
  docId,
  content,
  headings,
}: {
  docId: string;
  content: string;
  headings?: readonly DocOutlineHeading[];
}) {
  const [open, setOpen] = useState(false);
  const containerRef = useRef<HTMLDivElement>(null);
  const outline = useMemo(() => headings ?? extractDocOutline(content), [content, headings]);
  const minOutlineLevel = Math.min(...outline.map(h => h.level));

  useEffect(() => {
    setOpen(false);
  }, [docId]);

  useEffect(() => {
    if (!open) return;
    function onKeyDown(event: KeyboardEvent) {
      if (event.key === "Escape") setOpen(false);
    }
    function onPointerDown(event: PointerEvent) {
      if (event.target instanceof Node && !containerRef.current?.contains(event.target)) {
        setOpen(false);
      }
    }
    document.addEventListener("keydown", onKeyDown);
    document.addEventListener("pointerdown", onPointerDown);
    return () => {
      document.removeEventListener("keydown", onKeyDown);
      document.removeEventListener("pointerdown", onPointerDown);
    };
  }, [open]);

  return (
    <div ref={containerRef} className="relative">
      <Button
        size="sm"
        variant={open ? "secondary" : "ghost"}
        aria-expanded={open}
        aria-label={t("docsOutlineToggle")}
        onClick={() => setOpen((prev) => !prev)}
        className="gap-1.5 text-caption"
      >
        <OutlineGlyph />
        <span>{t("docsOutlineToggle")}</span>
        {outline.length > 0 && <Badge tone="neutral">{outline.length}</Badge>}
      </Button>

      {open && (
        <nav
          aria-label={t("docsOutlineTitle")}
          className={`absolute top-full right-0 z-30 mt-1 w-72 max-w-[calc(100vw-2rem)] rounded-panel border border-divider bg-surface p-2.5 shadow-(--shadow-popover) ${popoverEnterClassName({ origin: "origin-top-right" })}`}
        >
          <div className="mb-1.5 flex items-center justify-between border-b border-divider pb-1.5">
            <span className="text-caption font-semibold text-ink">{t("docsOutlineTitle")}</span>
            <Button
              size="sm"
              variant="ghost"
              aria-label={t("docsOutlineClose")}
              onClick={() => setOpen(false)}
              className="h-6 px-1.5 text-caption"
            >
              {t("close")}
            </Button>
          </div>

          {outline.length > 0 ? (
            <ul className="grid max-h-72 gap-0.5 overflow-y-auto">
              {outline.map((heading, index) => (
                <li key={`${heading.slug}-${heading.line}`}>
                  <button
                    type="button"
                    style={{ paddingLeft: `${(heading.level - minOutlineLevel) * 0.75 + 0.5}rem` }}
                    onClick={() => {
                      scrollToOutlineHeading(heading, index);
                      setOpen(false);
                    }}
                    className="flex w-full cursor-pointer items-center gap-2 rounded-control py-1.5 pr-2 text-left text-caption text-ink/90 transition-colors hover:bg-surface-subtle hover:text-ink"
                  >
                    <span className="shrink-0 font-mono text-[10px] text-muted">
                      H{heading.level}
                    </span>
                    <span className="min-w-0 flex-1 truncate">{heading.text}</span>
                  </button>
                </li>
              ))}
            </ul>
          ) : (
            <p className="px-2 py-4 text-center text-caption text-muted">{t("docOutlineEmpty")}</p>
          )}
        </nav>
      )}
    </div>
  );
}
