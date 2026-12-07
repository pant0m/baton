import { useId, type ReactNode } from "react";
import {
  antigravityGradientPng,
  hermesPng,
  praisonAiPng,
  qoderPng,
} from "./cli-logo-rasters";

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
    case "kimi":
    case "kimi_code":
      return "kimi";
    case "qoderclicn":
      return "qoder";
    case "omp":
      return "pi";
    case "zeroclaw":
      // Its site, app, dashboard and README each use a different illustration; none is a published mark.
      return "generic";
    case "antigravity":
    case "opencode":
    case "pi":
    case "qwen":
    case "qwenpaw":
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
 * The vendor's official mark for each supported agent CLI, with its source noted per case.
 * Marks stay `aria-hidden` and contain no `<text>` or `<title>` nodes, so badges keep their
 * exact accessible text. Single-colour black or white marks use `currentColor` to follow the theme.
 */
export function CLILogo({ cli, size = "sm", className = "" }: {
  cli: string;
  size?: CLILogoSize;
  className?: string;
}): ReactNode {
  const localId = useId();
  const kind = normalizeCliKey(cli);
  const svgClass = `inline-block shrink-0 ${sizeClasses[size]} ${className}`.trim();

  switch (kind) {
    case "claude":
      // https://claude.ai/favicon.svg (Anthropic trademark; the same mark is `claude` in Bootstrap Icons, MIT)
      return (
        <svg aria-hidden="true" data-cli-logo="claude" viewBox="6 6 236 236" fill="none" className={svgClass}>
          <path
            fill="#D97757"
            d="M52.43 162.87L98.78 136.88L99.55 134.6L98.78 133.33H96.49L88.72 132.86L62.23 132.15L39.31 131.21L17.02 130.03L11.42 128.84L6.2 121.87L6.71 118.45L11.42 115.26L18.17 115.85L33.07 116.91L55.48 118.45L71.66 119.39L95.73 121.87H99.55L100.06 120.34L98.78 119.39L97.77 118.45L74.59 102.73L49.5 86.19L36.38 76.62L29.38 71.78L25.81 67.29L24.28 57.36L30.65 50.27L39.31 50.86L41.48 51.45L50.26 58.19L68.98 72.72L93.44 90.68L97 93.63L98.44 92.67L98.66 91.98L97 89.26L83.76 65.28L69.62 40.82L63.25 30.66L61.6 24.63C60.96 22.1 60.58 20.01 60.58 17.42L67.84 7.5L71.91 6.2L81.72 7.5L85.79 11.04L91.91 24.99L101.71 46.85L117 76.62L121.45 85.48L123.87 93.63L124.76 96.12H126.29V94.7L127.57 77.92L129.86 57.36L132.15 30.89L132.91 23.45L136.61 14.47L143.99 9.63L149.72 12.34L154.44 19.08L153.8 23.45L151 41.65L145.52 70.12L141.96 89.26H143.99L146.41 86.78L156.09 74.02L172.27 53.7L179.4 45.66L187.8 36.8L193.15 32.55H203.34L210.73 43.65L207.41 55.12L196.97 68.35L188.31 79.57L175.9 96.21L168.19 109.58L168.88 110.69L170.74 110.53L198.75 104.5L213.91 101.79L231.99 98.71L240.14 102.5L241.04 106.39L237.85 114.31L218.5 119.04L195.83 123.64L162.07 131.59L161.7 131.89L162.14 132.55L177.36 133.93L183.85 134.28H199.77L229.45 136.52L237.22 141.6L241.8 147.87L241.04 152.71L229.06 158.74L213.02 154.96L175.45 145.98L162.59 142.79H160.81V143.85L171.5 154.37L191.24 172.09L215.82 195.01L217.09 200.68L213.91 205.17L210.6 204.7L188.95 188.39L180.54 181.07L161.7 165.12H160.42V166.77L164.75 173.15L187.8 207.77L188.95 218.41L187.29 221.83L181.31 223.96L174.81 222.78L161.19 203.75L147.31 182.49L136.1 163.34L134.75 164.2L128.07 235.42L125.02 239.08L117.89 241.8L111.9 237.31L108.72 229.98L111.9 215.45L115.72 196.55L118.78 181.54L121.58 162.87L123.29 156.64L123.14 156.22L121.77 156.45L107.7 175.75L86.3 204.7L69.37 222.78L65.29 224.43L58.29 220.77L58.92 214.27L62.87 208.48L86.3 178.71L100.44 160.16L109.55 149.51L109.46 147.97L108.96 147.92L46.7 188.51L35.62 189.93L30.78 185.44L31.42 178.12L33.71 175.75L52.43 162.87Z"
          />
        </svg>
      );

    case "codex":
      // OpenAI Blossom, `openai` in Bootstrap Icons https://icons.getbootstrap.com/icons/openai/ (MIT); OpenAI trademark, see https://openai.com/brand
      return (
        <svg aria-hidden="true" data-cli-logo="codex" viewBox="0 0 16 16" fill="currentColor" className={svgClass}>
          <path d="M14.949 6.547a3.94 3.94 0 0 0-.348-3.273 4.11 4.11 0 0 0-4.4-1.934A4.1 4.1 0 0 0 8.423.2 4.15 4.15 0 0 0 6.305.086a4.1 4.1 0 0 0-1.891.948 4.04 4.04 0 0 0-1.158 1.753 4.1 4.1 0 0 0-1.563.679A4 4 0 0 0 .554 4.72a3.99 3.99 0 0 0 .502 4.731 3.94 3.94 0 0 0 .346 3.274 4.11 4.11 0 0 0 4.402 1.933c.382.425.852.764 1.377.995.526.231 1.095.35 1.67.346 1.78.002 3.358-1.132 3.901-2.804a4.1 4.1 0 0 0 1.563-.68 4 4 0 0 0 1.14-1.253 3.99 3.99 0 0 0-.506-4.716m-6.097 8.406a3.05 3.05 0 0 1-1.945-.694l.096-.054 3.23-1.838a.53.53 0 0 0 .265-.455v-4.49l1.366.778q.02.011.025.035v3.722c-.003 1.653-1.361 2.992-3.037 2.996m-6.53-2.75a2.95 2.95 0 0 1-.36-2.01l.095.057L5.29 12.09a.53.53 0 0 0 .527 0l3.949-2.246v1.555a.05.05 0 0 1-.022.041L6.473 13.3c-1.454.826-3.311.335-4.15-1.098m-.85-6.94A3.02 3.02 0 0 1 3.07 3.949v3.785a.51.51 0 0 0 .262.451l3.93 2.237-1.366.779a.05.05 0 0 1-.048 0L2.585 9.342a2.98 2.98 0 0 1-1.113-4.094zm11.216 2.571L8.747 5.576l1.362-.776a.05.05 0 0 1 .048 0l3.265 1.86a3 3 0 0 1 1.173 1.207 2.96 2.96 0 0 1-.27 3.2 3.05 3.05 0 0 1-1.36.997V8.279a.52.52 0 0 0-.276-.445m1.36-2.015-.097-.057-3.226-1.855a.53.53 0 0 0-.53 0L6.249 6.153V4.598a.04.04 0 0 1 .019-.04L9.533 2.7a3.07 3.07 0 0 1 3.257.139c.474.325.843.778 1.066 1.303.223.526.289 1.103.191 1.664zM5.503 8.575 4.139 7.8a.05.05 0 0 1-.026-.037V4.049c0-.57.166-1.127.476-1.607s.752-.864 1.275-1.105a3.08 3.08 0 0 1 3.234.41l-.096.054-3.23 1.838a.53.53 0 0 0-.265.455zm.742-1.577 1.758-1 1.762 1v2l-1.755 1-1.762-1z" />
        </svg>
      );

    case "antigravity":
      // Mark from the site header of https://antigravity.google/ (Google trademark)
      return (
        <svg aria-hidden="true" data-cli-logo="antigravity" viewBox="14 14 152 152" fill="none" className={svgClass}>
          <defs>
            <clipPath id={localId}>
              <path d="M144.25 149.06C151.75 154.69 163 150.94 152.69 140.62C121.75 110.62 128.31 28.12 89.87 28.12C51.44 28.12 58 110.62 27.06 140.62C15.81 151.88 28 154.69 35.5 149.06C64.56 129.38 62.69 94.69 89.87 94.69C117.06 94.69 115.19 129.38 144.25 149.06Z" />
            </clipPath>
          </defs>
          <path
            fill="#3186FF"
            d="M144.25 149.06C151.75 154.69 163 150.94 152.69 140.62C121.75 110.62 128.31 28.12 89.87 28.12C51.44 28.12 58 110.62 27.06 140.62C15.81 151.88 28 154.69 35.5 149.06C64.56 129.38 62.69 94.69 89.87 94.69C117.06 94.69 115.19 129.38 144.25 149.06Z"
          />
          <g clipPath={`url(#${localId})`}>
            <image x="20" y="26" width="140" height="129" preserveAspectRatio="none" href={antigravityGradientPng} />
          </g>
        </svg>
      );

    case "cursor":
      // CUBE_2D from the brand kit on https://cursor.com/brand (Anysphere trademark; light and dark variants differ only in colour)
      return (
        <svg aria-hidden="true" data-cli-logo="cursor" viewBox="0 0 466.73 532.09" fill="currentColor" className={svgClass}>
          <path d="M457.43 125.94L244.42 2.96c-6.84-3.95-15.28-3.95-22.12 0L9.3 125.94c-5.75 3.32-9.3 9.46-9.3 16.11v247.99c0 6.65 3.55 12.79 9.3 16.11l213.01 122.98c6.84 3.95 15.28 3.95 22.12 0l213.01-122.98c5.75-3.32 9.3-9.46 9.3-16.11v-247.99c0-6.65-3.55-12.79-9.3-16.11h-0.01ZM444.05 151.99l-205.63 356.16c-1.39 2.4-5.06 1.42-5.06-1.36v-233.21c0-4.66-2.49-8.97-6.53-11.31L24.87 145.67c-2.4-1.39-1.42-5.06 1.36-5.06h411.26c5.84 0 9.49 6.33 6.57 11.39h-0.01Z" />
        </svg>
      );

    case "grok":
      // Mark from https://grok.com/images/favicon.svg without its tile (xAI trademark)
      return (
        <svg aria-hidden="true" data-cli-logo="grok" viewBox="48 48 416 416" fill="currentColor" className={svgClass}>
          <path d="M210.48 312.76L343.46 210.38C349.98 205.36 359.3 207.32 362.41 215.12C378.76 256.23 371.45 305.64 338.93 339.56C306.4 373.49 261.14 380.93 219.77 363.98L174.58 385.8C239.39 432.01 318.1 420.58 367.29 369.25C406.3 328.56 418.39 273.1 407.09 223.09L407.19 223.2C390.81 149.73 411.22 120.36 453.03 60.31C454.02 58.88 455.01 57.46 456 56L400.98 113.38V113.2L210.45 312.79" />
          <path d="M183.04 337.64C136.52 291.29 144.54 219.57 184.24 178.2C213.59 147.59 261.68 135.1 303.67 153.46L348.75 131.75C340.63 125.63 330.22 119.04 318.27 114.41C264.28 91.24 199.63 102.77 155.74 148.52C113.51 192.55 100.24 260.25 123.04 318.03C140.07 361.21 112.15 391.75 84.02 422.57C74.06 433.5 64.06 444.43 56 456L183.01 337.68" />
        </svg>
      );

    case "kimi":
      // "K only" mark from the Moonshot AI brand guide https://github.com/MoonshotAI/Branding-Guide/tree/main/scenarios/04-k-only (Moonshot AI trademark)
      return (
        <svg aria-hidden="true" data-cli-logo="kimi" viewBox="0 0 24 25" fill="none" className={svgClass}>
          <path
            fill="#1783FF"
            d="M21.72 0.94C22.95 0.94 23.95 1.94 23.95 3.17C23.95 4.4 22.95 5.4 21.72 5.4H19.75C19.6 5.4 19.49 5.28 19.49 5.14V3.17C19.49 1.94 20.49 0.94 21.72 0.94Z"
          />
          <path
            fill="currentColor"
            d="M9.39 13.95L17.82 5.59C17.98 5.43 17.89 5.12 17.68 5.12H13.14C13.14 5.12 13.04 5.14 13 5.18L3.92 14.19C3.78 14.33 3.57 14.21 3.57 13.98V5.39C3.57 5.24 3.47 5.12 3.35 5.12H0.22C0.1 5.12 0 5.24 0 5.39V23.92C0 24.07 0.1 24.19 0.22 24.19H3.35C3.47 24.19 3.57 24.07 3.57 23.92V20.14C3.57 20.06 3.6 19.98 3.65 19.93L6.47 17.14C6.54 17.07 6.63 17.06 6.71 17.11L14.24 22.65C15.47 23.48 16.85 23.99 18.25 24.14C18.37 24.15 18.48 24.03 18.48 23.87V20.31C18.48 20.17 18.4 20.06 18.29 20.05C17.47 19.92 16.66 19.6 15.94 19.11L9.42 14.39C9.28 14.3 9.27 14.07 9.39 13.95Z"
          />
        </svg>
      );

    case "opencode":
      // Mark from https://opencode.ai/brand (opencode-logo-*-square.svg; project MIT); the inner block is the lighter tone of each variant
      return (
        <svg aria-hidden="true" data-cli-logo="opencode" viewBox="-30 0 300 300" fill="currentColor" className={svgClass}>
          <path d="M180 240H60V120H180V240Z" opacity="0.25" />
          <path d="M180 60H60V240H180V60ZM240 300H0V0H240V300Z" />
        </svg>
      );

    case "pi":
      // https://pi.dev/logo-auto.svg (project MIT, https://github.com/earendil-works/pi)
      return (
        <svg aria-hidden="true" data-cli-logo="pi" viewBox="150 150 500 500" fill="none" className={svgClass}>
          <path fill="#F09082" d="M165.29 165.29H517.36V400H400V282.65H165.29Z" />
          <path fill="#4D9ABF" d="M165.29 282.65H282.65V400H400V517.36H282.65V634.72H165.29Z" />
          <path fill="#F1BE58" d="M517.36 400H634.72V634.72H517.36Z" />
        </svg>
      );

    case "gemini":
      // Gemini sparkle https://www.gstatic.com/lamda/images/gemini_sparkle_v002_d4735304ff6292a690345.svg (Google trademark)
      return (
        <svg aria-hidden="true" data-cli-logo="gemini" viewBox="0 0 28 28" fill="none" className={svgClass}>
          <defs>
            <radialGradient
              id={localId}
              cx="0"
              cy="0"
              r="1"
              gradientUnits="userSpaceOnUse"
              gradientTransform="translate(2.77876 11.3795) rotate(18.6832) scale(29.8025 238.737)"
            >
              <stop offset="0.0671246" stopColor="#9168C0" />
              <stop offset="0.342551" stopColor="#5684D1" />
              <stop offset="0.672076" stopColor="#1BA1E3" />
            </radialGradient>
          </defs>
          <path
            fill={`url(#${localId})`}
            d="M14 28C14 26.06 13.63 24.24 12.88 22.54C12.16 20.84 11.17 19.36 9.91 18.1C8.65 16.84 7.16 15.84 5.46 15.12C3.76 14.37 1.94 14 0 14C1.94 14 3.76 13.64 5.46 12.92C7.16 12.17 8.65 11.17 9.91 9.91C11.17 8.65 12.16 7.16 12.88 5.46C13.63 3.76 14 1.94 14 0C14 1.94 14.36 3.76 15.09 5.46C15.83 7.16 16.84 8.65 18.1 9.91C19.36 11.17 20.84 12.16 22.54 12.92C24.24 13.64 26.06 14 28 14C26.06 14 24.24 14.37 22.54 15.12C20.84 15.84 19.36 16.84 18.1 18.1C16.84 19.36 15.83 20.84 15.09 22.54C14.36 24.24 14 26.06 14 28Z"
          />
        </svg>
      );

    case "qwen":
      // https://github.com/QwenLM/qwen-code/blob/main/packages/desktop/bootstrap/qwen-code-logo.svg (Apache-2.0)
      return (
        <svg aria-hidden="true" data-cli-logo="qwen" viewBox="17.5 27.7 135.6 135.6" fill="#082DFF" className={svgClass}>
          <path d="M130.06 43.66h-33.37c0-1.42-0.37-2.84-1.1-4.11l-4.47-7.74c-1.47-2.54-4.18-4.11-7.12-4.11h-8.93c-2.94 0-5.65 1.57-7.12 4.11l-13.68 23.69c-1.47 2.54-1.47 5.67 0 8.22l4.47 7.74c1.47 2.54 4.18 4.11 7.12 4.11h64.19c2.94 0 5.65-1.57 7.12-4.11l4.47-7.74c1.47-2.54 1.47-5.67 0-8.22l-4.47-7.74c-1.47-2.54-4.18-4.11-7.12-4.11Z" />
          <path d="M19.75 83.66l16.68 28.9c-1.23 0.71-2.27 1.74-3.01 3.01l-4.47 7.74c-1.47 2.54-1.47 5.67 0 8.22l4.47 7.74c1.47 2.54 4.18 4.11 7.12 4.11h27.35c2.94 0 5.65-1.57 7.12-4.11l4.47-7.74c1.47-2.54 1.47-5.67 0-8.22l-32.1-55.59c-1.47-2.54-4.18-4.11-7.12-4.11h-8.93c-2.94 0-5.65 1.57-7.12 4.11l-4.47 7.74c-1.47 2.54-1.47 5.67 0 8.22Z" />
          <path d="M109.55 159.19l16.68-28.9c1.23 0.71 2.64 1.1 4.11 1.1h8.93c2.94 0 5.65-1.57 7.12-4.11l4.47-7.74c1.47-2.54 1.47-5.67 0-8.22l-13.68-23.69c-1.47-2.54-4.18-4.11-7.12-4.11h-8.93c-2.94 0-5.65 1.57-7.12 4.11l-32.1 55.59c-1.47 2.54-1.47 5.67 0 8.22l4.47 7.74c1.47 2.54 4.18 4.11 7.12 4.11h8.93c2.94 0 5.65-1.57 7.12-4.11Z" />
        </svg>
      );

    case "qwenpaw":
      // Symbol from https://qwenpaw.agentscope.io/qwenpaw-symbol.svg (project Apache-2.0, https://github.com/agentscope-ai/QwenPaw);
      // the ellipses are written out instead of as Bezier paths, and the black ring follows the theme
      return (
        <svg aria-hidden="true" data-cli-logo="qwenpaw" viewBox="-30 0 235.4 235.4" fill="currentColor" className={svgClass}>
          <path
            fillRule="evenodd"
            d="M0 149.54a83.11 80.46 0 1 0 166.22 0a83.11 80.46 0 1 0-166.22 0ZM35.75 149.54a47.36 45.85 0 1 0 94.72 0a47.36 45.85 0 1 0-94.72 0Z"
          />
          <rect x="131.89" y="152.26" width="34.33" height="77.74" />
          <g fill="#FF9D4D">
            <ellipse cx="99.29" cy="27.66" rx="22.59" ry="21.69" transform="rotate(-8.1 99.29 27.66)" />
            <ellipse cx="40.67" cy="39.51" rx="22.59" ry="21.69" transform="rotate(-8.1 40.67 39.51)" />
            <ellipse cx="152.22" cy="53.27" rx="22.59" ry="21.69" transform="rotate(-25.86 152.22 53.27)" />
          </g>
        </svg>
      );

    case "copilot":
      // `copilot-16` from GitHub Octicons https://primer.style/octicons/ (MIT)
      return (
        <svg aria-hidden="true" data-cli-logo="copilot" viewBox="0 0 16 16" fill="currentColor" className={svgClass}>
          <path d="M7.998 15.035c-4.562 0-7.873-2.914-7.998-3.749V9.338c.085-.628.677-1.686 1.588-2.065.013-.07.024-.143.036-.218.029-.183.06-.384.126-.612-.201-.508-.254-1.084-.254-1.656 0-.87.128-1.769.693-2.484.579-.733 1.494-1.124 2.724-1.261 1.206-.134 2.262.034 2.944.765.05.053.096.108.139.165.044-.057.094-.112.143-.165.682-.731 1.738-.899 2.944-.765 1.23.137 2.145.528 2.724 1.261.566.715.693 1.614.693 2.484 0 .572-.053 1.148-.254 1.656.066.228.098.429.126.612.012.076.024.148.037.218.924.385 1.522 1.471 1.591 2.095v1.872c0 .766-3.351 3.795-8.002 3.795Zm0-1.485c2.28 0 4.584-1.11 5.002-1.433V7.862l-.023-.116c-.49.21-1.075.291-1.727.291-1.146 0-2.059-.327-2.71-.991A3.222 3.222 0 0 1 8 6.303a3.24 3.24 0 0 1-.544.743c-.65.664-1.563.991-2.71.991-.652 0-1.236-.081-1.727-.291l-.023.116v4.255c.419.323 2.722 1.433 5.002 1.433ZM6.762 2.83c-.193-.206-.637-.413-1.682-.297-1.019.113-1.479.404-1.713.7-.247.312-.369.789-.369 1.554 0 .793.129 1.171.308 1.371.162.181.519.379 1.442.379.853 0 1.339-.235 1.638-.54.315-.322.527-.827.617-1.553.117-.935-.037-1.395-.241-1.614Zm4.155-.297c-1.044-.116-1.488.091-1.681.297-.204.219-.359.679-.242 1.614.091.726.303 1.231.618 1.553.299.305.784.54 1.638.54.922 0 1.28-.198 1.442-.379.179-.2.308-.578.308-1.371 0-.765-.123-1.242-.37-1.554-.233-.296-.693-.587-1.713-.7Z" />
          <path d="M6.25 9.037a.75.75 0 0 1 .75.75v1.501a.75.75 0 0 1-1.5 0V9.787a.75.75 0 0 1 .75-.75Zm4.25.75v1.501a.75.75 0 0 1-1.5 0V9.787a.75.75 0 0 1 1.5 0Z" />
        </svg>
      );

    case "amp":
      // Wordmark from https://ampcode.com/favicon.svg without its tile (Amp trademark)
      return (
        <svg aria-hidden="true" data-cli-logo="amp" viewBox="-2 -60 285 285" fill="currentColor" className={svgClass}>
          <path d="M236.01 20C260.43 20 280.6 37.41 280.6 64.74C280.6 93.53 260.06 114.17 233.52 114.17C224.16 114.17 215.64 112.42 208.63 108.49C202.89 105.27 198.2 100.61 194.92 94.34L188.12 141.82L187.95 143.02H174.21L174.45 141.42L191.77 22.49H205.37L203.94 31.34C212.14 23.86 223.2 20 236.01 20ZM47.08 20.15C56.44 20.15 65 21.9 72.05 25.85C77.82 29.08 82.53 33.77 85.83 40.09L88.12 23.69L88.29 22.49H101.86L89.16 110.63L88.99 111.83H75.41L76.72 102.86C68.59 110.46 57.4 114.32 44.59 114.32C20.17 114.32 0 96.91 0 69.58C0 40.79 20.54 20.15 47.08 20.15ZM116.23 110.64L116.06 111.83H102.48L115.35 23.69L115.52 22.49H129.08L116.23 110.64ZM140.67 110.64L140.5 111.83H126.92L139.79 23.69L139.96 22.49H153.52L140.67 110.64ZM177.96 22.49L165.11 110.64L164.94 111.83H151.36L164.22 23.69L164.4 22.49H177.96ZM48.49 31.98C27.86 31.98 14.01 48.38 14.01 68.95C14.01 77.79 16.81 86.18 22.31 92.33C27.8 98.47 36.06 102.49 47.24 102.49C67.85 102.49 81.71 85.95 81.71 65.37C81.71 55.41 78.25 47.08 72.41 41.24C66.58 35.41 58.29 31.98 48.49 31.98ZM233.36 31.83C212.75 31.83 198.89 48.37 198.89 68.95C198.89 78.91 202.36 87.24 208.19 93.07C214.02 98.91 222.31 102.34 232.12 102.34C252.74 102.33 266.59 85.94 266.59 65.37C266.59 56.53 263.8 48.14 258.29 41.99C252.81 35.86 244.54 31.83 233.36 31.83Z" />
        </svg>
      );

    case "qoder":
      return (
        <svg aria-hidden="true" data-cli-logo="qoder" viewBox="0 0 48 48" fill="none" className={svgClass}>
          <image width="48" height="48" href={qoderPng} />
        </svg>
      );

    case "kiro":
      // https://kiro.dev/icon.svg (Amazon Web Services trademark)
      return (
        <svg aria-hidden="true" data-cli-logo="kiro" viewBox="0 0 1200 1200" fill="none" className={svgClass}>
          <rect width="1200" height="1200" rx="260" fill="#9046FF" />
          <path
            fill="#fff"
            d="M398.55 818.91C316.31 1001.03 491.48 1046.74 620.67 940.16C658.69 1059.66 801.05 970.47 852.23 877.79C964.79 673.57 919.32 465.36 907.64 422.37C827.64 129.44 427.62 128.95 358.8 423.87C342.65 475.54 342.4 534.18 333.46 595.05C328.99 625.86 325.51 645.49 313.83 677.78C306.87 696.42 297.68 712.82 282.77 740.64C259.92 783.88 269.6 867.11 387.87 823.88L399.05 818.91H398.55Z"
          />
          <path
            fill="#000"
            d="M636.12 549.35C603.33 549.35 598.36 510.1 598.36 486.74C598.36 465.62 602.09 448.98 609.29 438.29C615.5 428.85 624.7 424.13 636.12 424.13C647.55 424.13 657.49 428.85 664.45 438.54C672.4 449.47 676.62 466.12 676.62 486.74C676.62 526 661.47 549.35 636.38 549.35H636.12ZM771.24 549.35C738.45 549.35 733.48 510.1 733.48 486.74C733.48 465.62 737.2 448.98 744.41 438.29C750.62 428.85 759.81 424.13 771.24 424.13C782.67 424.13 792.61 428.85 799.56 438.54C807.52 449.47 811.74 466.12 811.74 486.74C811.74 526 796.59 549.35 771.49 549.35H771.24Z"
          />
        </svg>
      );

    case "cline":
      // https://cline.bot/assets/branding/logos/cline-icon-dark.svg (project Apache-2.0, https://github.com/cline/cline)
      return (
        <svg aria-hidden="true" data-cli-logo="cline" viewBox="0 0 112 112" fill="currentColor" className={svgClass}>
          <path d="M56 6.4C62.07 6.4 66.4 10.88 66.4 16.46C66.4 18 66.06 20.06 65.51 22.4H83.01C88.42 22.4 92.8 26.78 92.8 32.19V45.86L105.07 58.64C105.36 58.95 105.37 59.44 105.07 59.75L92.8 72.53V86.21C92.8 91.62 88.42 96 83.01 96H28.99C23.58 96 19.2 91.62 19.2 86.21V72.53L6.93 59.75C6.63 59.44 6.63 58.95 6.93 58.64L19.2 45.86V32.19C19.2 26.78 23.58 22.4 28.99 22.4H46.49C45.94 20.06 45.6 18 45.6 16.46C45.6 10.88 49.93 6.4 56 6.4ZM40.91 44.8C38.04 44.8 35.71 47.13 35.71 50V68.4C35.71 71.27 38.04 73.6 40.91 73.6C43.78 73.6 46.11 71.27 46.11 68.4V50C46.11 47.13 43.78 44.8 40.91 44.8ZM70.51 44.8C67.64 44.8 65.31 47.13 65.31 50V68.4C65.31 71.27 67.64 73.6 70.51 73.6C73.38 73.6 75.71 71.27 75.71 68.4V50C75.71 47.13 73.38 44.8 70.51 44.8Z" />
        </svg>
      );

    case "hermes":
      return (
        <svg aria-hidden="true" data-cli-logo="hermes" viewBox="0 0 48 48" fill="none" className={svgClass}>
          <image width="48" height="48" href={hermesPng} />
        </svg>
      );

    case "openclaw":
      // https://openclaw.ai/favicon.svg (project MIT, https://github.com/openclaw/openclaw)
      return (
        <svg aria-hidden="true" data-cli-logo="openclaw" viewBox="0 0 120 120" fill="none" className={svgClass}>
          <defs>
            <linearGradient id={localId} x1="0%" y1="0%" x2="100%" y2="100%">
              <stop offset="0%" stopColor="#ff4d4d" />
              <stop offset="100%" stopColor="#991b1b" />
            </linearGradient>
          </defs>
          <g fill={`url(#${localId})`}>
            <path d="M60 10C30 10 15 35 15 55C15 75 30 95 45 100L45 110L55 110L55 100C55 100 60 102 65 100L65 110L75 110L75 100C90 95 105 75 105 55C105 35 90 10 60 10Z" />
            <path d="M20 45C5 40 0 50 5 60C10 70 20 65 25 55C28 48 25 45 20 45Z" />
            <path d="M100 45C115 40 120 50 115 60C110 70 100 65 95 55C92 48 95 45 100 45Z" />
          </g>
          <path d="M45 15Q35 5 30 8M75 15Q85 5 90 8" stroke="#ff4d4d" strokeWidth="3" strokeLinecap="round" />
          <circle cx="45" cy="35" r="6" fill="#181A1F" />
          <circle cx="75" cy="35" r="6" fill="#181A1F" />
          <circle cx="46" cy="34" r="2.5" fill="#DDE2E9" opacity="0.82" />
          <circle cx="76" cy="34" r="2.5" fill="#DDE2E9" opacity="0.82" />
        </svg>
      );

    case "praisonai":
      return (
        <svg aria-hidden="true" data-cli-logo="praisonai" viewBox="0 0 48 48" fill="none" className={svgClass}>
          <image width="48" height="48" href={praisonAiPng} />
        </svg>
      );

    default:
      // Neutral terminal glyph for CLIs without a verified official mark
      return (
        <svg aria-hidden="true" data-cli-logo="generic" viewBox="0 0 24 24" fill="none" className={svgClass}>
          <rect x="3" y="4.5" width="18" height="15" rx="3" stroke="currentColor" strokeWidth="1.85" />
          <path d="M7.5 9.5 10.5 12l-3 2.5" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" />
          <path d="M12.5 14.5H16.5" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" />
        </svg>
      );
  }
}
