import { useId, type ReactNode } from "react";

export type CLILogoSize = "xs" | "sm" | "md";

const sizeClasses: Record<CLILogoSize, string> = {
  xs: "size-3.5",
  sm: "size-4",
  md: "size-5",
};

function normalizeCliKey(cli: string): string {
  const key = cli.trim().toLowerCase().replace(/[-\s]+/gu, "_");
  switch (key) {
    case "claude":
    case "claude_code":
      return "claude";
    case "codex":
    case "openai":
      return "codex";
    case "cursor":
    case "cursor_cli":
      return "cursor";
    case "grok":
    case "xai":
      return "grok";
    case "gemini":
    case "gemini_cli":
      return "gemini";
    case "qoderclicn":
      return "qoder";
    case "qwenpaw":
      return "qwen";
    case "omp":
      return "pi";
    case "zeroclaw":
      return "openclaw";
    case "antigravity":
    case "opencode":
    case "pi":
    case "qwen":
    case "copilot":
    case "amp":
    case "qoder":
    case "kiro":
    case "cline":
    case "hermes":
    case "openclaw":
    case "praisonai":
      return key;
    default:
      return "generic";
  }
}

/**
 * Native brand vector mark for each supported agent CLI.
 * Uses pure vector paths (`aria-hidden="true"`, no `<text>` nodes) so badges keep exact accessible text.
 */
export function CLILogo({ cli, size = "sm", className = "" }: {
  cli: string;
  size?: CLILogoSize;
  className?: string;
}): ReactNode {
  const gradientId = useId();
  const kind = normalizeCliKey(cli);
  const svgClass = `inline-block shrink-0 ${sizeClasses[size]} ${className}`.trim();

  switch (kind) {
    case "claude":
      // Anthropic Claude terracotta sunburst starburst (#D97757)
      return (
        <svg aria-hidden="true" data-cli-logo="claude" viewBox="0 0 24 24" fill="none" className={svgClass}>
          <g stroke="#D97757" strokeWidth="2.1" strokeLinecap="round">
            <path d="M12 2.5V8.4" />
            <path d="M12 15.6V21.5" />
            <path d="M2.5 12H8.4" />
            <path d="M15.6 12H21.5" />
            <path d="M5.28 5.28L9.45 9.45" />
            <path d="M14.55 14.55L18.72 18.72" />
            <path d="M18.72 5.28L14.55 9.45" />
            <path d="M9.45 14.55L5.28 18.72" />
          </g>
          <g stroke="#D97757" strokeWidth="1.5" strokeLinecap="round" opacity="0.82">
            <path d="M8.36 3.22L10.35 8.03" />
            <path d="M13.65 15.97L15.64 20.78" />
            <path d="M15.64 3.22L13.65 8.03" />
            <path d="M10.35 15.97L8.36 20.78" />
            <path d="M3.22 8.36L8.03 10.35" />
            <path d="M15.97 13.65L20.78 15.64" />
            <path d="M20.78 8.36L15.97 10.35" />
            <path d="M8.03 13.65L3.22 15.64" />
          </g>
          <circle cx="12" cy="12" r="2.2" fill="#D97757" />
        </svg>
      );

    case "codex":
      // OpenAI hexagonal knot swirl (dark-adaptive currentColor)
      return (
        <svg aria-hidden="true" data-cli-logo="codex" viewBox="0 0 24 24" fill="none" className={svgClass}>
          <path
            d="M21.05 9.86a5.36 5.36 0 0 0-.46-4.4 5.42 5.42 0 0 0-5.84-2.59 5.37 5.37 0 0 0-4.05-1.8 5.42 5.42 0 0 0-5.17 3.76 5.36 5.36 0 0 0-3.58 2.6 5.42 5.42 0 0 0 .67 6.36 5.36 5.36 0 0 0 .46 4.4 5.42 5.42 0 0 0 5.84 2.59 5.37 5.37 0 0 0 4.05 1.8 5.42 5.42 0 0 0 5.17-3.76 5.36 5.36 0 0 0 3.58-2.6 5.42 5.42 0 0 0-.67-6.36Z"
            stroke="currentColor"
            strokeWidth="1.75"
            strokeLinejoin="round"
          />
          <path
            d="M12 8.6 14.95 10.3v3.4L12 15.4 9.05 13.7v-3.4L12 8.6Z"
            stroke="currentColor"
            strokeWidth="1.5"
            strokeLinejoin="round"
          />
          <path
            d="M12 8.6V3.5M14.95 10.3l4.4-2.55M14.95 13.7l4.4 2.55M12 15.4v5.1M9.05 13.7l-4.4 2.55M9.05 10.3l-4.4-2.55"
            stroke="currentColor"
            strokeWidth="1.5"
            strokeLinecap="round"
          />
        </svg>
      );

    case "antigravity":
      // Antigravity faceted prism "A" delta on dark badge with indigo-blue-cyan gradient
      return (
        <svg aria-hidden="true" data-cli-logo="antigravity" viewBox="0 0 24 24" fill="none" className={svgClass}>
          <defs>
            <linearGradient id={gradientId} x1="4" y1="3" x2="20" y2="21" gradientUnits="userSpaceOnUse">
              <stop offset="0%" stopColor="#6366F1" />
              <stop offset="52%" stopColor="#2563EB" />
              <stop offset="100%" stopColor="#06B6D4" />
            </linearGradient>
          </defs>
          <rect x="1.5" y="1.5" width="21" height="21" rx="5.5" fill="#0F172A" />
          <path d="M12 4.4 18.6 18.6H15.2L12 11.4 8.8 18.6H5.4L12 4.4Z" fill={`url(#${gradientId})`} />
          <path d="M12 11.4 15.2 18.6H12V11.4Z" fill="#93C5FD" opacity="0.45" />
          <path d="M9.6 15.6H14.4L13.5 17.5H10.5L9.6 15.6Z" fill="#E0F2FE" />
        </svg>
      );

    case "cursor":
      // Cursor 3D isometric faceted cube
      return (
        <svg aria-hidden="true" data-cli-logo="cursor" viewBox="0 0 24 24" fill="none" className={svgClass}>
          <polygon points="12,2 21,7 12,12 3,7" fill="currentColor" opacity="0.28" />
          <polygon points="3,7 12,12 12,22 3,17" fill="currentColor" opacity="0.62" />
          <polygon points="21,7 12,12 12,22 21,17" fill="currentColor" opacity="0.95" />
          <polygon points="12,6.2 17.5,9.3 12,16.5 10.6,12.2 6.5,9.3" fill="currentColor" />
        </svg>
      );

    case "grok":
      // xAI Grok bold diagonal slash-orbit mark
      return (
        <svg aria-hidden="true" data-cli-logo="grok" viewBox="0 0 24 24" fill="none" className={svgClass}>
          <path
            d="M17.8 8.3A7.5 7.5 0 1 0 19.2 14.2"
            stroke="currentColor"
            strokeWidth="2.3"
            strokeLinecap="round"
          />
          <path
            d="M4.5 19.5 19.8 4.2"
            stroke="currentColor"
            strokeWidth="2.4"
            strokeLinecap="round"
          />
          <circle cx="17.8" cy="14.2" r="1.45" fill="currentColor" />
        </svg>
      );

    case "opencode":
      // OpenCode rounded square terminal prompt glyph
      return (
        <svg aria-hidden="true" data-cli-logo="opencode" viewBox="0 0 24 24" fill="none" className={svgClass}>
          <rect x="2.5" y="3.5" width="19" height="17" rx="4" stroke="currentColor" strokeWidth="2" />
          <path d="M7.5 9.25 10.75 12 7.5 14.75" stroke="currentColor" strokeWidth="2.1" strokeLinecap="round" strokeLinejoin="round" />
          <path d="M12.75 14.75H16.75" stroke="currentColor" strokeWidth="2.1" strokeLinecap="round" />
        </svg>
      );

    case "pi":
      // Pi mathematical π glyph in violet/indigo (pure vector paths, zero <text>)
      return (
        <svg aria-hidden="true" data-cli-logo="pi" viewBox="0 0 24 24" fill="none" className={svgClass}>
          <defs>
            <linearGradient id={gradientId} x1="4" y1="5" x2="20" y2="19" gradientUnits="userSpaceOnUse">
              <stop offset="0%" stopColor="#8B5CF6" />
              <stop offset="100%" stopColor="#4F46E5" />
            </linearGradient>
          </defs>
          <path
            d="M4.2 8.2C5.2 6.8 6.6 6.4 8.5 6.4H19.6"
            stroke={`url(#${gradientId})`}
            strokeWidth="2.4"
            strokeLinecap="round"
          />
          <path
            d="M9.4 6.6C9.2 12.1 8.6 15.8 7 18.8"
            stroke={`url(#${gradientId})`}
            strokeWidth="2.4"
            strokeLinecap="round"
          />
          <path
            d="M15.4 6.6V16.2C15.4 17.8 16.3 18.7 17.6 18.7C18.5 18.7 19.2 18.2 19.6 17.4"
            stroke={`url(#${gradientId})`}
            strokeWidth="2.4"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        </svg>
      );

    case "gemini":
      // Google Gemini 4-pointed sparkle star (#4285F4 -> #9B72CB)
      return (
        <svg aria-hidden="true" data-cli-logo="gemini" viewBox="0 0 24 24" fill="none" className={svgClass}>
          <defs>
            <linearGradient id={gradientId} x1="3" y1="3" x2="21" y2="21" gradientUnits="userSpaceOnUse">
              <stop offset="0%" stopColor="#4285F4" />
              <stop offset="55%" stopColor="#6E78E8" />
              <stop offset="100%" stopColor="#9B72CB" />
            </linearGradient>
          </defs>
          <path
            d="M12 2C12 8.1 15.9 12 22 12C15.9 12 12 15.9 12 22C12 15.9 8.1 12 2 12C8.1 12 12 8.1 12 2Z"
            fill={`url(#${gradientId})`}
          />
        </svg>
      );

    case "qwen":
      // Qwen faceted hexagonal diamond spark
      return (
        <svg aria-hidden="true" data-cli-logo="qwen" viewBox="0 0 24 24" fill="none" className={svgClass}>
          <path
            d="M12 2.6 19.8 7.1v9.8L12 21.4 4.2 16.9V7.1L12 2.6Z"
            stroke="#615CED"
            strokeWidth="2"
            strokeLinejoin="round"
          />
          <path d="M12 7.2 16 12l-4 4.8L8 12l4-4.8Z" fill="#615CED" />
        </svg>
      );

    case "copilot":
      // GitHub Copilot visor goggles mark
      return (
        <svg aria-hidden="true" data-cli-logo="copilot" viewBox="0 0 24 24" fill="none" className={svgClass}>
          <path
            d="M4.5 11.5C4.5 8 7.5 6 12 6s7.5 2 7.5 5.5v4.5c0 1.4-1.1 2.5-2.5 2.5H7c-1.4 0-2.5-1.1-2.5-2.5v-4.5Z"
            stroke="currentColor"
            strokeWidth="1.9"
          />
          <path d="M9.5 12v2.5M14.5 12v2.5" stroke="currentColor" strokeWidth="2.1" strokeLinecap="round" />
          <path d="M2.5 12.5v2M21.5 12.5v2" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" />
        </svg>
      );

    case "amp":
      // Amp electric chevron bolt
      return (
        <svg aria-hidden="true" data-cli-logo="amp" viewBox="0 0 24 24" fill="none" className={svgClass}>
          <path
            d="M13.6 2.5 5.2 13.2h5.9L9.8 21.5 18.8 10.8h-5.9l.7-8.3Z"
            fill="#F97316"
          />
        </svg>
      );

    case "qoder":
      // Qoder geometric Q-ring with diagonal code tail
      return (
        <svg aria-hidden="true" data-cli-logo="qoder" viewBox="0 0 24 24" fill="none" className={svgClass}>
          <circle cx="11.2" cy="11.2" r="7.2" stroke="#0EA5E9" strokeWidth="2.3" />
          <path d="M15.2 15.2 20.5 20.5" stroke="#0EA5E9" strokeWidth="2.4" strokeLinecap="round" />
          <circle cx="11.2" cy="11.2" r="2.2" fill="#0EA5E9" />
        </svg>
      );

    case "kiro":
      // Kiro faceted violet ghost-chevron mark
      return (
        <svg aria-hidden="true" data-cli-logo="kiro" viewBox="0 0 24 24" fill="none" className={svgClass}>
          <path
            d="M6.2 19.6V10.8a5.8 5.8 0 0 1 11.6 0v8.8l-3.2-2.2-2.6 2.2-2.6-2.2-3.2 2.2Z"
            fill="#8B5CF6"
            opacity="0.2"
            stroke="#8B5CF6"
            strokeWidth="1.9"
            strokeLinejoin="round"
          />
          <circle cx="10" cy="11" r="1.2" fill="#8B5CF6" />
          <circle cx="14" cy="11" r="1.2" fill="#8B5CF6" />
        </svg>
      );

    case "cline":
      // Cline minimalist visor capsule mark
      return (
        <svg aria-hidden="true" data-cli-logo="cline" viewBox="0 0 24 24" fill="none" className={svgClass}>
          <rect x="3.5" y="6.5" width="17" height="11" rx="5.5" stroke="#D97706" strokeWidth="2" />
          <circle cx="9.2" cy="12" r="1.6" fill="#D97706" />
          <circle cx="14.8" cy="12" r="1.6" fill="#D97706" />
          <path d="M12 3.5V6.5" stroke="#D97706" strokeWidth="2" strokeLinecap="round" />
        </svg>
      );

    case "hermes":
      // Hermes winged chevron mark
      return (
        <svg aria-hidden="true" data-cli-logo="hermes" viewBox="0 0 24 24" fill="none" className={svgClass}>
          <path d="M3.5 7.5 11 12l-7.5 4.5" stroke="#0D9488" strokeWidth="2.1" strokeLinecap="round" strokeLinejoin="round" />
          <path d="M10.5 7.5 18 12l-7.5 4.5" stroke="#0D9488" strokeWidth="2.1" strokeLinecap="round" strokeLinejoin="round" opacity="0.65" />
          <path d="M16.5 12H21" stroke="#0D9488" strokeWidth="2.1" strokeLinecap="round" />
        </svg>
      );

    case "openclaw":
      // OpenClaw three-talon geometric arc mark
      return (
        <svg aria-hidden="true" data-cli-logo="openclaw" viewBox="0 0 24 24" fill="none" className={svgClass}>
          <path d="M6.5 5.5C5.2 10 5.5 14.8 8 18.8" stroke="#EF4444" strokeWidth="2.2" strokeLinecap="round" />
          <path d="M12 4.2C11.4 9.5 11.7 15 13 19.6" stroke="#EF4444" strokeWidth="2.2" strokeLinecap="round" />
          <path d="M17.5 6C17.8 10.5 17.5 15 15.8 18.5" stroke="#EF4444" strokeWidth="2.2" strokeLinecap="round" />
        </svg>
      );

    case "praisonai":
      // PraisonAI geometric triad network mark
      return (
        <svg aria-hidden="true" data-cli-logo="praisonai" viewBox="0 0 24 24" fill="none" className={svgClass}>
          <path d="M12 5.2 5.5 17.5h13L12 5.2Z" stroke="#E11D48" strokeWidth="1.9" strokeLinejoin="round" />
          <circle cx="12" cy="5.2" r="2.1" fill="#E11D48" />
          <circle cx="5.5" cy="17.5" r="2.1" fill="#E11D48" />
          <circle cx="18.5" cy="17.5" r="2.1" fill="#E11D48" />
        </svg>
      );

    default:
      // Fallback: clean terminal glyph
      return (
        <svg aria-hidden="true" data-cli-logo="generic" viewBox="0 0 24 24" fill="none" className={svgClass}>
          <rect x="3" y="4.5" width="18" height="15" rx="3" stroke="currentColor" strokeWidth="1.85" />
          <path d="M7.5 9.5 10.5 12l-3 2.5" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" />
          <path d="M12.5 14.5H16.5" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" />
        </svg>
      );
  }
}
