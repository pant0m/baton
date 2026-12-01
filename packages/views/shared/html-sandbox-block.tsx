import { CheckIcon, CopyIcon, useCopy } from "@baton/ui";
import { useEffect, useMemo, useState } from "react";
import { t } from "../i18n";

export const SANDBOX_CSP_CONTENT =
  "default-src 'none'; img-src data: blob:; style-src 'unsafe-inline'; script-src 'unsafe-inline'; form-action 'none'; base-uri 'none'; connect-src 'none';";

export const SANDBOX_CSP_META = `<meta http-equiv="Content-Security-Policy" content="${SANDBOX_CSP_CONTENT}">`;

const MAX_AUTO_PREVIEW_CHARS = 120_000;

type ViewportPreset = "auto" | "desktop" | "mobile";

function stripUnsafeHeadDirectives(rawHtml: string): string {
  // Strip any <base ...> tags and any user-supplied Content-Security-Policy <meta> tags.
  return rawHtml
    .replace(/<base\b(?:[^>"']|"[^"]*"|'[^']*')*>/gi, "")
    .replace(/<\/base\s*>/gi, "")
    .replace(/<meta\b(?:[^>"']|"[^"]*"|'[^']*')*>/gi, match =>
      /\bhttp-equiv\s*=\s*(?:"[^"]*content-security-policy[^"]*"|'[^']*content-security-policy[^']*'|[^\s>]*content-security-policy[^\s>]*)/i.test(
        match,
      )
        ? ""
        : match,
    );
}

export function buildSandboxedHtmlDoc(rawHtml: string): string {
  const cleaned = stripUnsafeHeadDirectives(rawHtml);

  if (/<head\b(?:[^>"']|"[^"]*"|'[^']*')*>/i.test(cleaned)) {
    return cleaned.replace(
      /<head\b(?:[^>"']|"[^"]*"|'[^']*')*>/i,
      headTag => `${headTag}\n${SANDBOX_CSP_META}\n<meta charset="utf-8">`,
    );
  }

  if (/<html\b(?:[^>"']|"[^"]*"|'[^']*')*>/i.test(cleaned)) {
    return cleaned.replace(
      /<html\b(?:[^>"']|"[^"]*"|'[^']*')*>/i,
      htmlTag => `${htmlTag}\n<head>\n${SANDBOX_CSP_META}\n<meta charset="utf-8">\n</head>`,
    );
  }

  return [
    "<!DOCTYPE html>",
    "<html>",
    "<head>",
    SANDBOX_CSP_META,
    '<meta charset="utf-8">',
    '<meta name="viewport" content="width=device-width, initial-scale=1">',
    "<style>*,*::before,*::after{box-sizing:border-box}body{margin:0;padding:16px;font-family:system-ui,-apple-system,sans-serif;line-height:1.5;color:#111827;background:#ffffff}</style>",
    "</head>",
    "<body>",
    cleaned,
    "</body>",
    "</html>",
  ].join("\n");
}

function shouldDefaultToPreview(source: string): boolean {
  const trimmed = source.trim();
  if (!trimmed || trimmed.length > MAX_AUTO_PREVIEW_CHARS) return false;
  return /<(?:!doctype|html|body|div|main|section|article|header|footer|nav|aside|p|h[1-6]|ul|ol|table|form|button|input|select|textarea|svg|canvas|style|script|figure|details)\b/i.test(
    trimmed,
  );
}

export function HtmlSandboxBlock({ source }: { source: string }) {
  const [tab, setTab] = useState<"preview" | "code">(() =>
    shouldDefaultToPreview(source) ? "preview" : "code",
  );
  const [viewport, setViewport] = useState<ViewportPreset>("auto");
  const [reloadNonce, setReloadNonce] = useState(0);
  const [fullscreen, setFullscreen] = useState(false);
  const { status, copy } = useCopy(1_500);
  const copied = status === "copied";

  const wrappedHtml = useMemo(() => buildSandboxedHtmlDoc(source), [source]);

  useEffect(() => {
    if (!fullscreen) return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        event.preventDefault();
        setFullscreen(false);
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [fullscreen]);

  const viewportFrameClass =
    viewport === "mobile"
      ? "w-[375px] max-w-full rounded-control border border-divider shadow-(--shadow-card)"
      : viewport === "desktop"
        ? "w-full max-w-[1024px] rounded-control border border-divider"
        : "w-full";

  const viewportSelector = (
    <div className="inline-flex items-center rounded-control border border-divider bg-surface p-0.5">
      {(
        [
          ["auto", t("richMediaViewportAuto")],
          ["desktop", t("richMediaViewportDesktop")],
          ["mobile", t("richMediaViewportMobile")],
        ] as const
      ).map(([preset, label]) => (
        <button
          key={preset}
          type="button"
          aria-pressed={viewport === preset}
          onClick={() => setViewport(preset)}
          className={`cursor-pointer rounded-control px-2 py-0.5 text-dense font-medium whitespace-nowrap transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action ${
            viewport === preset ? "bg-info-surface text-ink" : "text-muted hover:text-ink"
          }`}
        >
          {label}
        </button>
      ))}
    </div>
  );

  const reloadButton = (
    <button
      type="button"
      onClick={() => setReloadNonce(n => n + 1)}
      aria-label={t("richMediaReloadSandbox")}
      title={t("richMediaReloadSandbox")}
      className="inline-flex cursor-pointer items-center gap-1 rounded-control border border-divider bg-surface px-2 py-1 text-dense font-medium whitespace-nowrap text-muted hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action"
    >
      <svg aria-hidden="true" viewBox="0 0 16 16" className="h-3.5 w-3.5 fill-none stroke-current" strokeWidth={1.5}>
        <path d="M13.5 8a5.5 5.5 0 1 1-1.45-3.72M13.5 2.5v2.75h-2.75" strokeLinecap="round" strokeLinejoin="round" />
      </svg>
      <span>{t("richMediaReloadSandbox")}</span>
    </button>
  );

  return (
    <div className="my-2 overflow-hidden rounded-control border border-divider bg-surface" data-rich-media="html-sandbox">
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-divider bg-canvas px-3 py-1.5">
        <div className="inline-flex rounded-control border border-divider bg-surface p-0.5" role="tablist" aria-label={t("richMediaSandboxTitle")}>
          <button
            type="button"
            role="tab"
            aria-selected={tab === "preview"}
            onClick={() => setTab("preview")}
            className={`cursor-pointer rounded-control px-2.5 py-1 text-dense font-medium whitespace-nowrap transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action ${
              tab === "preview" ? "bg-info-surface text-ink" : "text-muted hover:text-ink"
            }`}
          >
            {t("richMediaPreviewTab")}
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={tab === "code"}
            onClick={() => setTab("code")}
            className={`cursor-pointer rounded-control px-2.5 py-1 text-dense font-medium whitespace-nowrap transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action ${
              tab === "code" ? "bg-info-surface text-ink" : "text-muted hover:text-ink"
            }`}
          >
            {t("richMediaCodeTab")}
          </button>
        </div>

        <div className="flex flex-wrap items-center gap-1.5">
          {tab === "preview" && (
            <>
              {viewportSelector}
              {reloadButton}
              <button
                type="button"
                onClick={() => setFullscreen(true)}
                className="inline-flex cursor-pointer items-center gap-1 rounded-control border border-divider bg-surface px-2 py-1 text-dense font-medium whitespace-nowrap text-muted hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action"
              >
                <svg aria-hidden="true" viewBox="0 0 16 16" className="h-3.5 w-3.5 fill-none stroke-current" strokeWidth={1.5}>
                  <path d="M2.5 6V2.5H6M10 2.5h3.5V6M13.5 10v3.5H10M6 13.5H2.5V10" strokeLinecap="round" strokeLinejoin="round" />
                </svg>
                <span>{t("richMediaFullscreenPreview")}</span>
              </button>
            </>
          )}
          {source.trim().length > 0 && (
            <button
              type="button"
              onClick={() => void copy(source)}
              aria-label={t(copied ? "richMediaCopied" : "richMediaCopySource")}
              className="inline-flex cursor-pointer items-center gap-1 rounded-control border border-divider bg-surface px-2 py-1 text-dense font-medium whitespace-nowrap text-muted hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action"
            >
              {copied ? <CheckIcon /> : <CopyIcon />}
              <span>{t(copied ? "richMediaCopied" : "richMediaCopySource")}</span>
            </button>
          )}
        </div>
      </div>

      {tab === "preview" ? (
        <div
          className={`flex justify-center overflow-x-auto bg-canvas ${
            viewport === "auto" ? "p-0" : "p-3"
          }`}
        >
          <iframe
            key={`inline-${reloadNonce}`}
            title={t("richMediaSandboxTitle")}
            sandbox="allow-scripts"
            referrerPolicy="no-referrer"
            srcDoc={wrappedHtml}
            className={`h-72 border-0 bg-white ${viewportFrameClass}`}
          />
        </div>
      ) : (
        <pre className="overflow-x-auto bg-canvas p-3 font-mono text-caption text-ink">
          <code>{source}</code>
        </pre>
      )}

      {fullscreen && (
        <div
          role="dialog"
          aria-modal="true"
          aria-label={t("richMediaSandboxTitle")}
          className="fixed inset-0 z-50 flex flex-col bg-canvas/95 p-4 backdrop-blur-xs"
          onClick={event => {
            if (event.target === event.currentTarget) setFullscreen(false);
          }}
        >
          <div className="mb-3 flex flex-wrap items-center justify-between gap-2 rounded-control border border-divider bg-surface px-4 py-2 shadow-(--shadow-card)">
            <span className="text-caption font-semibold text-ink">{t("richMediaSandboxTitle")}</span>
            <div className="flex flex-wrap items-center gap-2">
              {viewportSelector}
              {reloadButton}
              <button
                type="button"
                onClick={() => setFullscreen(false)}
                className="inline-flex cursor-pointer items-center gap-1 rounded-control border border-divider bg-canvas px-2.5 py-1 text-dense font-medium whitespace-nowrap text-ink hover:bg-info-surface focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action"
              >
                <span>{t("richMediaCloseFullscreen")}</span>
              </button>
            </div>
          </div>
          <div className="flex flex-1 justify-center overflow-auto rounded-control border border-divider bg-canvas p-4">
            <iframe
              key={`modal-${reloadNonce}`}
              title={t("richMediaSandboxTitle")}
              sandbox="allow-scripts"
              referrerPolicy="no-referrer"
              srcDoc={wrappedHtml}
              className={`h-full min-h-[360px] border-0 bg-white ${viewportFrameClass}`}
            />
          </div>
        </div>
      )}
    </div>
  );
}
