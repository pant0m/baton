import type { ReactNode } from "react";

export type AvatarStyle = "flat" | "pixel";

export type AvatarPresetId =
  | "preset:chief-fox"
  | "preset:animal-fox"
  | "preset:animal-cat"
  | "preset:animal-shiba"
  | "preset:animal-panda"
  | "preset:animal-owl"
  | "preset:animal-rabbit"
  | "preset:animal-capybara"
  | "preset:animal-penguin"
  | "preset:animal-bear"
  | "preset:animal-koala"
  | "preset:animal-frog"
  | "preset:animal-otter"
  | "preset:pixel-fox"
  | "preset:pixel-cat"
  | "preset:pixel-shiba"
  | "preset:pixel-panda"
  | "preset:pixel-owl"
  | "preset:pixel-rabbit"
  | "preset:pixel-frog"
  | "preset:pixel-penguin";

export interface AvatarPreset {
  id: AvatarPresetId;
  style: AvatarStyle;
  /** Light and dark container background + ring classes. */
  surfaceClass: string;
  /** Whether this preset is the signature Chief of Staff icon. */
  chiefOnly?: boolean;
  render: () => ReactNode;
}

function PixelSprite({ rows, palette }: {
  rows: readonly string[];
  palette: Readonly<Record<string, string>>;
}) {
  const cells: ReactNode[] = [];
  rows.forEach((row, y) => {
    for (let x = 0; x < row.length; x++) {
      const ch = row[x]!;
      if (ch === ".") continue;
      const fill = palette[ch];
      if (!fill) continue;
      cells.push(<rect key={`${x}-${y}`} x={x} y={y} width={1} height={1} fill={fill} />);
    }
  });
  return (
    <svg viewBox="0 0 12 12" className="size-full p-[10%]" shapeRendering="crispEdges" aria-hidden="true">
      {cells}
    </svg>
  );
}

function FlatSvg({ children }: { children: ReactNode }) {
  return (
    <svg viewBox="0 0 32 32" className="size-full" fill="none" aria-hidden="true">
      {children}
    </svg>
  );
}

// ── Exclusive Chief of Staff: Navigator Fox wearing mission-control headset ──
function ChiefFoxSvg() {
  return (
    <FlatSvg>
      {/* Headset arch */}
      <path d="M6.5 16.5C6.5 9.8 10.7 5.5 16 5.5C21.3 5.5 25.5 9.8 25.5 16.5" stroke="#1f3a40" strokeWidth="2.4" strokeLinecap="round" />
      {/* Pointed fox ears */}
      <path d="M7.5 15L8.2 6.8L14.3 11.2Z" fill="#e86f2c" />
      <path d="M9.1 13.1L9.4 8.7L12.7 11.2Z" fill="#ffd9bc" />
      <path d="M24.5 15L23.8 6.8L17.7 11.2Z" fill="#e86f2c" />
      <path d="M22.9 13.1L22.6 8.7L19.3 11.2Z" fill="#ffd9bc" />
      {/* Fox head */}
      <path d="M6.6 17.6C6.6 12.2 10.6 9.6 16 9.6C21.4 9.6 25.4 12.2 25.4 17.6C25.4 22.8 20.6 26.5 16 26.5C11.4 26.5 6.6 22.8 6.6 17.6Z" fill="#ef7d34" />
      {/* Cream cheeks & snout */}
      <path d="M7.4 18.6C9.5 18.4 12.3 19.6 16 22.3C19.7 19.6 22.5 18.4 24.6 18.6C24 23 20.1 26.3 16 26.3C11.9 26.3 8 23 7.4 18.6Z" fill="#fff6eb" />
      {/* Headset earcups */}
      <rect x="4.6" y="14.2" width="2.8" height="6" rx="1.4" fill="#1f3a40" />
      <rect x="24.6" y="14.2" width="2.8" height="6" rx="1.4" fill="#1f3a40" />
      <circle cx="6" cy="17.2" r="0.85" fill="#2dd4bf" />
      <circle cx="26" cy="17.2" r="0.85" fill="#2dd4bf" />
      {/* Bright eyes */}
      <circle cx="12.2" cy="16.5" r="1.55" fill="#1e242b" />
      <circle cx="19.8" cy="16.5" r="1.55" fill="#1e242b" />
      <circle cx="12.7" cy="16" r="0.55" fill="#ffffff" />
      <circle cx="20.3" cy="16" r="0.55" fill="#ffffff" />
      {/* Cute nose & smile */}
      <ellipse cx="16" cy="20.2" rx="1.7" ry="1.25" fill="#1e242b" />
      <path d="M14.3 22.5C15 23.3 17 23.3 17.7 22.5" stroke="#1e242b" strokeWidth="1.25" strokeLinecap="round" />
      {/* Mic boom + glowing tip */}
      <path d="M25.5 19.4C24.8 22.4 22.5 23.6 19.6 23.4" stroke="#1f3a40" strokeWidth="1.4" strokeLinecap="round" />
      <circle cx="19.1" cy="23.4" r="1.25" fill="#14b8a6" />
    </FlatSvg>
  );
}

// ── 12 Flat Cute Vector Animals ──
function AnimalFoxSvg() {
  return (
    <FlatSvg>
      <path d="M7.5 15.2L8.4 6.6L14.5 11.4Z" fill="#e97232" />
      <path d="M9.1 13.1L9.6 8.8L12.9 11.4Z" fill="#ffe1c7" />
      <path d="M24.5 15.2L23.6 6.6L17.5 11.4Z" fill="#e97232" />
      <path d="M22.9 13.1L22.4 8.8L19.1 11.4Z" fill="#ffe1c7" />
      <path d="M6.5 17.6C6.5 12.1 10.6 9.8 16 9.8C21.4 9.8 25.5 12.1 25.5 17.6C25.5 22.9 20.6 26.6 16 26.6C11.4 26.6 6.5 22.9 6.5 17.6Z" fill="#f3863d" />
      <path d="M7.2 18.8C9.6 18.5 12.4 19.8 16 22.5C19.6 19.8 22.4 18.5 24.8 18.8C24.2 23.2 20.2 26.4 16 26.4C11.8 26.4 7.8 23.2 7.2 18.8Z" fill="#fff7ee" />
      <circle cx="11.9" cy="16.7" r="1.5" fill="#231f20" />
      <circle cx="20.1" cy="16.7" r="1.5" fill="#231f20" />
      <circle cx="12.4" cy="16.2" r="0.5" fill="#ffffff" />
      <circle cx="20.6" cy="16.2" r="0.5" fill="#ffffff" />
      <circle cx="10" cy="19.6" r="1.4" fill="#fda4af" opacity="0.55" />
      <circle cx="22" cy="19.6" r="1.4" fill="#fda4af" opacity="0.55" />
      <ellipse cx="16" cy="20.3" rx="1.65" ry="1.2" fill="#231f20" />
      <path d="M14.4 22.7C15.1 23.5 16.9 23.5 17.6 22.7" stroke="#231f20" strokeWidth="1.2" strokeLinecap="round" />
    </FlatSvg>
  );
}

function AnimalCatSvg() {
  return (
    <FlatSvg>
      <path d="M7.8 15L8.6 7.4L14.2 11.4Z" fill="#f2a65a" />
      <path d="M9.4 13.4L9.9 9.4L12.8 11.4Z" fill="#ffd4d8" />
      <path d="M24.2 15L23.4 7.4L17.8 11.4Z" fill="#f2a65a" />
      <path d="M22.6 13.4L22.1 9.4L19.2 11.4Z" fill="#ffd4d8" />
      <ellipse cx="16" cy="18.2" rx="9.4" ry="8.1" fill="#f7b76e" />
      {/* Tabby forehead stripes */}
      <path d="M16 10.5V13.4M13.5 10.9L14.1 13.2M18.5 10.9L17.9 13.2" stroke="#d48136" strokeWidth="1.4" strokeLinecap="round" />
      {/* Whiskers */}
      <path d="M6.2 18.6L9.4 19.1M6.4 21L9.5 20.6M25.8 18.6L22.6 19.1M25.6 21L22.5 20.6" stroke="#b56c2a" strokeWidth="1.05" strokeLinecap="round" />
      {/* Eyes */}
      <circle cx="12.1" cy="17.2" r="1.5" fill="#231f20" />
      <circle cx="19.9" cy="17.2" r="1.5" fill="#231f20" />
      <circle cx="12.6" cy="16.7" r="0.5" fill="#ffffff" />
      <circle cx="20.4" cy="16.7" r="0.5" fill="#ffffff" />
      {/* Nose & W mouth */}
      <path d="M14.7 19.5H17.3L16 21Z" fill="#f0758c" />
      <path d="M13.6 21.8C14.3 22.8 15.5 22.6 16 21.5C16.5 22.6 17.7 22.8 18.4 21.8" stroke="#4a2e19" strokeWidth="1.15" strokeLinecap="round" strokeLinejoin="round" />
    </FlatSvg>
  );
}

function AnimalShibaSvg() {
  return (
    <FlatSvg>
      <path d="M7.6 15.2L9.2 7.5L14.4 11.5Z" fill="#dc9246" />
      <path d="M9.3 13.5L10.2 9.4L13 11.5Z" fill="#fce4c4" />
      <path d="M24.4 15.2L22.8 7.5L17.6 11.5Z" fill="#dc9246" />
      <path d="M22.7 13.5L21.8 9.4L19 11.5Z" fill="#fce4c4" />
      <ellipse cx="16" cy="18.1" rx="9.5" ry="8.3" fill="#e69e4f" />
      {/* White shiba cheeks & muzzle */}
      <path d="M7.7 18.8C9.8 17.8 12.2 17.8 13.7 19.2C14.8 17.8 17.2 17.8 18.3 19.2C19.8 17.8 22.2 17.8 24.3 18.8C23.8 23.4 20.4 26.3 16 26.3C11.6 26.3 8.2 23.4 7.7 18.8Z" fill="#fff7ec" />
      {/* Iconic cream eyebrows */}
      <ellipse cx="12.2" cy="14.2" rx="1.4" ry="0.95" fill="#fff7ec" />
      <ellipse cx="19.8" cy="14.2" rx="1.4" ry="0.95" fill="#fff7ec" />
      <circle cx="12.1" cy="16.8" r="1.45" fill="#231f20" />
      <circle cx="19.9" cy="16.8" r="1.45" fill="#231f20" />
      <circle cx="12.6" cy="16.3" r="0.5" fill="#ffffff" />
      <circle cx="20.4" cy="16.3" r="0.5" fill="#ffffff" />
      <ellipse cx="16" cy="19.9" rx="1.75" ry="1.25" fill="#231f20" />
      <path d="M13.9 22.3C14.8 23.3 17.2 23.3 18.1 22.3" stroke="#231f20" strokeWidth="1.2" strokeLinecap="round" />
    </FlatSvg>
  );
}

function AnimalPandaSvg() {
  return (
    <FlatSvg>
      <circle cx="9.2" cy="10.2" r="3.4" fill="#26292e" />
      <circle cx="22.8" cy="10.2" r="3.4" fill="#26292e" />
      <ellipse cx="16" cy="17.8" rx="9.4" ry="8.4" fill="#ffffff" stroke="#d8e2dc" strokeWidth="0.9" />
      {/* Eye patches */}
      <ellipse cx="11.6" cy="17.1" rx="2.9" ry="2.4" transform="rotate(-14 11.6 17.1)" fill="#26292e" />
      <ellipse cx="20.4" cy="17.1" rx="2.9" ry="2.4" transform="rotate(14 20.4 17.1)" fill="#26292e" />
      {/* Bright eyes */}
      <circle cx="12" cy="16.9" r="0.95" fill="#ffffff" />
      <circle cx="20" cy="16.9" r="0.95" fill="#ffffff" />
      <circle cx="12.2" cy="16.9" r="0.45" fill="#181a1f" />
      <circle cx="19.8" cy="16.9" r="0.45" fill="#181a1f" />
      {/* Cheeks */}
      <circle cx="9.2" cy="20.2" r="1.4" fill="#fda4af" opacity="0.6" />
      <circle cx="22.8" cy="20.2" r="1.4" fill="#fda4af" opacity="0.6" />
      <ellipse cx="16" cy="19.8" rx="1.65" ry="1.15" fill="#26292e" />
      <path d="M14.2 22.1C15 23 17 23 17.8 22.1" stroke="#26292e" strokeWidth="1.2" strokeLinecap="round" />
    </FlatSvg>
  );
}

function AnimalOwlSvg() {
  return (
    <FlatSvg>
      {/* Ear tufts */}
      <path d="M7.8 14L8.2 7.8L13.2 10.8Z" fill="#635a8c" />
      <path d="M24.2 14L23.8 7.8L18.8 10.8Z" fill="#635a8c" />
      <ellipse cx="16" cy="17.8" rx="9.2" ry="8.6" fill="#766ca3" />
      {/* Cream facial discs */}
      <circle cx="12.1" cy="16.8" r="4.1" fill="#f7f2e8" />
      <circle cx="19.9" cy="16.8" r="4.1" fill="#f7f2e8" />
      {/* Big wise eyes */}
      <circle cx="12.1" cy="16.8" r="2.2" fill="#231f33" />
      <circle cx="19.9" cy="16.8" r="2.2" fill="#231f33" />
      <circle cx="12.8" cy="16.1" r="0.7" fill="#ffffff" />
      <circle cx="20.6" cy="16.1" r="0.7" fill="#ffffff" />
      {/* Golden beak */}
      <path d="M14.4 19.6H17.6L16 22.7Z" fill="#f5a623" />
      {/* Belly feather accents */}
      <path d="M12.2 24.1C13 24.9 14.2 24.9 15 24.1M17 24.1C17.8 24.9 19 24.9 19.8 24.1" stroke="#ece6f7" strokeWidth="1.2" strokeLinecap="round" />
    </FlatSvg>
  );
}

function AnimalRabbitSvg() {
  return (
    <FlatSvg>
      {/* Tall bunny ears */}
      <ellipse cx="12" cy="10.2" rx="2.6" ry="6.2" transform="rotate(-8 12 10.2)" fill="#ffffff" stroke="#e9d8de" strokeWidth="0.8" />
      <ellipse cx="12" cy="10.5" rx="1.3" ry="4.1" transform="rotate(-8 12 10.5)" fill="#f9b8c6" />
      <ellipse cx="20" cy="10.2" rx="2.6" ry="6.2" transform="rotate(8 20 10.2)" fill="#ffffff" stroke="#e9d8de" strokeWidth="0.8" />
      <ellipse cx="20" cy="10.5" rx="1.3" ry="4.1" transform="rotate(8 20 10.5)" fill="#f9b8c6" />
      {/* Head */}
      <ellipse cx="16" cy="19.8" rx="8.6" ry="7.1" fill="#ffffff" stroke="#e9d8de" strokeWidth="0.8" />
      <circle cx="12.4" cy="19" r="1.4" fill="#2d232a" />
      <circle cx="19.6" cy="19" r="1.4" fill="#2d232a" />
      <circle cx="12.8" cy="18.6" r="0.45" fill="#ffffff" />
      <circle cx="20" cy="18.6" r="0.45" fill="#ffffff" />
      <circle cx="9.8" cy="21.4" r="1.5" fill="#fda4af" opacity="0.65" />
      <circle cx="22.2" cy="21.4" r="1.5" fill="#fda4af" opacity="0.65" />
      <ellipse cx="16" cy="21" rx="1.3" ry="0.95" fill="#f48ca3" />
      <path d="M14.3 22.8C15 23.6 17 23.6 17.7 22.8" stroke="#5c424d" strokeWidth="1.15" strokeLinecap="round" />
    </FlatSvg>
  );
}

function AnimalCapybaraSvg() {
  return (
    <FlatSvg>
      {/* Cute tiny yuzu tangerine perched on head */}
      <circle cx="16" cy="8.2" r="2.7" fill="#f59e0b" />
      <path d="M16 5.6C17 4.4 18.4 4.5 18.8 5.4C17.8 6 16.8 6.1 16 5.6Z" fill="#4d9a48" />
      {/* Tiny round side ears */}
      <circle cx="8.6" cy="13.4" r="2.1" fill="#8b6245" />
      <circle cx="23.4" cy="13.4" r="2.1" fill="#8b6245" />
      {/* Cozy rectangular-round capybara head */}
      <rect x="7" y="10.8" width="18" height="15.4" rx="7.6" fill="#a87c58" />
      {/* Darker snout */}
      <rect x="10.2" y="17.8" width="11.6" height="7.6" rx="3.8" fill="#8a6042" />
      {/* Zen relaxed eyes */}
      <path d="M10.4 15.8C11.1 15.1 12.3 15.1 13 15.8" stroke="#291d14" strokeWidth="1.45" strokeLinecap="round" />
      <path d="M19 15.8C19.7 15.1 20.9 15.1 21.6 15.8" stroke="#291d14" strokeWidth="1.45" strokeLinecap="round" />
      {/* Nostrils & gentle smile */}
      <circle cx="13.6" cy="20.4" r="0.95" fill="#291d14" />
      <circle cx="18.4" cy="20.4" r="0.95" fill="#291d14" />
      <path d="M16 21.5V23.2M14.4 23.4C15.1 24 16.9 24 17.6 23.4" stroke="#291d14" strokeWidth="1.15" strokeLinecap="round" />
    </FlatSvg>
  );
}

function AnimalPenguinSvg() {
  return (
    <FlatSvg>
      <ellipse cx="16" cy="17.4" rx="9.2" ry="9.4" fill="#334155" />
      {/* Crisp white heart-shaped face */}
      <path d="M9.4 17.4C9.4 13.8 11.7 12.2 13.7 12.2C14.8 12.2 15.6 12.8 16 13.5C16.4 12.8 17.2 12.2 18.3 12.2C20.3 12.2 22.6 13.8 22.6 17.4C22.6 22.5 19.6 25.4 16 25.4C12.4 25.4 9.4 22.5 9.4 17.4Z" fill="#ffffff" />
      <circle cx="12.6" cy="16.5" r="1.45" fill="#1e293b" />
      <circle cx="19.4" cy="16.5" r="1.45" fill="#1e293b" />
      <circle cx="13" cy="16" r="0.5" fill="#ffffff" />
      <circle cx="19.8" cy="16" r="0.5" fill="#ffffff" />
      <circle cx="10.7" cy="19.3" r="1.35" fill="#fda4af" opacity="0.65" />
      <circle cx="21.3" cy="19.3" r="1.35" fill="#fda4af" opacity="0.65" />
      {/* Sunny beak */}
      <path d="M13.6 19.2C14.4 18.4 17.6 18.4 18.4 19.2L16 22.4Z" fill="#f59e0b" />
    </FlatSvg>
  );
}

function AnimalBearSvg() {
  return (
    <FlatSvg>
      <circle cx="9.2" cy="10.5" r="3.4" fill="#9c6644" />
      <circle cx="9.2" cy="10.5" r="1.7" fill="#deb896" />
      <circle cx="22.8" cy="10.5" r="3.4" fill="#9c6644" />
      <circle cx="22.8" cy="10.5" r="1.7" fill="#deb896" />
      <ellipse cx="16" cy="18" rx="9.4" ry="8.4" fill="#b0754d" />
      <ellipse cx="16" cy="20.6" rx="4.5" ry="3.6" fill="#f3dfc9" />
      <circle cx="12" cy="16.2" r="1.45" fill="#231914" />
      <circle cx="20" cy="16.2" r="1.45" fill="#231914" />
      <circle cx="12.5" cy="15.7" r="0.5" fill="#ffffff" />
      <circle cx="20.5" cy="15.7" r="0.5" fill="#ffffff" />
      <ellipse cx="16" cy="19.5" rx="1.8" ry="1.25" fill="#3a2518" />
      <path d="M14.2 22C15 22.9 17 22.9 17.8 22" stroke="#3a2518" strokeWidth="1.2" strokeLinecap="round" />
    </FlatSvg>
  );
}

function AnimalKoalaSvg() {
  return (
    <FlatSvg>
      {/* Big fluffy koala ears */}
      <circle cx="7.4" cy="14.2" r="4.3" fill="#8b96a3" />
      <circle cx="7.6" cy="14.4" r="2.3" fill="#e6ebef" />
      <circle cx="24.6" cy="14.2" r="4.3" fill="#8b96a3" />
      <circle cx="24.4" cy="14.4" r="2.3" fill="#e6ebef" />
      <ellipse cx="16" cy="17.8" rx="8.6" ry="8.1" fill="#9ea8b4" />
      <circle cx="11.9" cy="16.5" r="1.4" fill="#1f242b" />
      <circle cx="20.1" cy="16.5" r="1.4" fill="#1f242b" />
      <circle cx="12.3" cy="16.1" r="0.45" fill="#ffffff" />
      <circle cx="20.5" cy="16.1" r="0.45" fill="#ffffff" />
      {/* Signature large dark koala nose */}
      <ellipse cx="16" cy="19.2" rx="2.3" ry="3.1" fill="#374151" />
      <ellipse cx="15.4" cy="18" rx="0.55" ry="0.9" fill="#6b7280" />
      <path d="M14.3 23.4C15.1 24.1 16.9 24.1 17.7 23.4" stroke="#374151" strokeWidth="1.15" strokeLinecap="round" />
    </FlatSvg>
  );
}

function AnimalFrogSvg() {
  return (
    <FlatSvg>
      {/* Raised frog eye bumps */}
      <circle cx="10.8" cy="11.8" r="3.6" fill="#65b864" />
      <circle cx="21.2" cy="11.8" r="3.6" fill="#65b864" />
      <ellipse cx="16" cy="18.6" rx="9.6" ry="7.4" fill="#6ec26d" />
      <ellipse cx="16" cy="21.4" rx="7.2" ry="4" fill="#c7efc2" />
      {/* Big cheerful frog eyes */}
      <circle cx="10.8" cy="11.8" r="2.1" fill="#ffffff" />
      <circle cx="21.2" cy="11.8" r="2.1" fill="#ffffff" />
      <circle cx="11" cy="11.9" r="1.15" fill="#1c2a1e" />
      <circle cx="21" cy="11.9" r="1.15" fill="#1c2a1e" />
      <circle cx="11.4" cy="11.5" r="0.4" fill="#ffffff" />
      <circle cx="21.4" cy="11.5" r="0.4" fill="#ffffff" />
      {/* Blush + wide happy smile */}
      <circle cx="9.6" cy="19.2" r="1.5" fill="#fda4af" opacity="0.65" />
      <circle cx="22.4" cy="19.2" r="1.5" fill="#fda4af" opacity="0.65" />
      <path d="M12.2 19.6C13.6 21.8 18.4 21.8 19.8 19.6" stroke="#224426" strokeWidth="1.35" strokeLinecap="round" />
    </FlatSvg>
  );
}

function AnimalOtterSvg() {
  return (
    <FlatSvg>
      <circle cx="8.2" cy="14.4" r="2.4" fill="#7c563c" />
      <circle cx="23.8" cy="14.4" r="2.4" fill="#7c563c" />
      <ellipse cx="16" cy="17.8" rx="9.1" ry="8.1" fill="#926749" />
      <ellipse cx="16" cy="20.4" rx="6.8" ry="5.1" fill="#f3e1cc" />
      <circle cx="12.2" cy="16.2" r="1.45" fill="#231914" />
      <circle cx="19.8" cy="16.2" r="1.45" fill="#231914" />
      <circle cx="12.7" cy="15.7" r="0.48" fill="#ffffff" />
      <circle cx="20.3" cy="15.7" r="0.48" fill="#ffffff" />
      <ellipse cx="16" cy="19.5" rx="2.1" ry="1.4" fill="#32231a" />
      <path d="M13.8 22.1C14.7 23 15.6 22.8 16 21.8C16.4 22.8 17.3 23 18.2 22.1" stroke="#32231a" strokeWidth="1.15" strokeLinecap="round" strokeLinejoin="round" />
      <path d="M7.5 19.8L10.3 20.1M7.7 21.6L10.5 21.3M24.5 19.8L21.7 20.1M24.3 21.6L21.5 21.3" stroke="#6f4d35" strokeWidth="1" strokeLinecap="round" />
    </FlatSvg>
  );
}

// ── 8 Crisp 8-bit Pixel Cute Animals (12x12 grid) ──
function PixelFoxSvg() {
  return (
    <PixelSprite
      rows={[
        "..o......o..",
        ".oao....oao.",
        ".oaoo..ooao.",
        ".oooooooooo.",
        "oooooooooooo",
        "ooekoooookeo",
        "oooooooooooo",
        ".wwoonnnoww.",
        "..wwwwwwww..",
        "...wwkkww...",
        "....wwww....",
        "............",
      ]}
      palette={{ o: "#ec7532", a: "#ffd8b8", w: "#fff6ec", k: "#1f242b", e: "#ffffff", n: "#1f242b" }}
    />
  );
}

function PixelCatSvg() {
  return (
    <PixelSprite
      rows={[
        "..c......c..",
        ".cpc....cpc.",
        ".cccdccdcc..",
        ".ccccdccccc.",
        "cccccccccccc",
        "ccekcccckecc",
        "cccccccccccc",
        ".cccppppccc.",
        "..cccpcccc..",
        "...cckkcc...",
        "....cccc....",
        "............",
      ]}
      palette={{ c: "#f4b165", d: "#cf7d2e", p: "#f48aa1", k: "#231f20", e: "#ffffff" }}
    />
  );
}

function PixelShibaSvg() {
  return (
    <PixelSprite
      rows={[
        "..s......s..",
        ".sws....sws.",
        ".sssoooosss.",
        ".sswsssswss.",
        "ssssssssssss",
        "sseksssskess",
        "sswwwwwwwwss",
        ".swwwnnwwws.",
        "..wwwwwwww..",
        "...wwkkww...",
        "....wwww....",
        "............",
      ]}
      palette={{ s: "#e19647", o: "#e19647", w: "#fff7ec", k: "#231f20", e: "#ffffff", n: "#231f20" }}
    />
  );
}

function PixelPandaSvg() {
  return (
    <PixelSprite
      rows={[
        ".kk......kk.",
        "kkk......kkk",
        ".kkwwwwwwkk.",
        ".wwwwwwwwww.",
        "wwkkwwwwkkww",
        "wkewkwwkewkw",
        "wwkkwwwwkkww",
        ".wrwwkkwwrw.",
        "..wwwwwwww..",
        "...wwkkww...",
        "....wwww....",
        "............",
      ]}
      palette={{ k: "#26292e", w: "#ffffff", e: "#ffffff", r: "#fda4af" }}
    />
  );
}

function PixelOwlSvg() {
  return (
    <PixelSprite
      rows={[
        ".p........p.",
        ".pp......pp.",
        ".pppppppppp.",
        "ppwwwppwwwpp",
        "pwkewppwkewp",
        "pwwkkppkkwwp",
        "ppwwwyywwwpp",
        ".ppppypyppp.",
        "..pppypppp..",
        "...ppllpp...",
        "....pppp....",
        "............",
      ]}
      palette={{ p: "#756aa1", w: "#f7f2e8", k: "#231f33", e: "#ffffff", y: "#f5a623", l: "#e4ddf5" }}
    />
  );
}

function PixelRabbitSvg() {
  return (
    <PixelSprite
      rows={[
        "...w....w...",
        "..wpw..wpw..",
        "..wpw..wpw..",
        "..wpw..wpw..",
        "..wwwwwwww..",
        ".wwwwwwwwww.",
        ".wwekwwkeww.",
        ".wrwwppwwrw.",
        "..wwwwwwww..",
        "...wwkkww...",
        "....wwww....",
        "............",
      ]}
      palette={{ w: "#ffffff", p: "#f8a8bc", k: "#2c2228", e: "#ffffff", r: "#fda4af" }}
    />
  );
}

function PixelFrogSvg() {
  return (
    <PixelSprite
      rows={[
        "..gg....gg..",
        ".gwwg..gwwg.",
        ".gwkg..gwkg.",
        ".gggggggggg.",
        "gggggggggggg",
        "grggggggggrg",
        "ggkkkkkkkkgg",
        ".ggllllllgg.",
        "..gllllllg..",
        "...gggggg...",
        "............",
        "............",
      ]}
      palette={{ g: "#65bc64", w: "#ffffff", k: "#1d3820", r: "#fda4af", l: "#c8f0c3" }}
    />
  );
}

function PixelPenguinSvg() {
  return (
    <PixelSprite
      rows={[
        "...bbbbbb...",
        "..bbbbbbbb..",
        ".bbwwbbwwbb.",
        ".bwwwwwwwwb.",
        "bbwkwwwwkwbb",
        "bbwwwwwwwwbb",
        "bbrwwyywwrbb",
        ".bwwwyywwwb.",
        "..bwwwwwwb..",
        "...bbbbbb...",
        "............",
        "............",
      ]}
      palette={{ b: "#334155", w: "#ffffff", k: "#1e293b", y: "#f59e0b", r: "#fda4af" }}
    />
  );
}

/** Squad cute paw emblem for `kind="squad"`. */
export function SquadPawSvg() {
  return (
    <FlatSvg>
      <circle cx="10.2" cy="13.2" r="2.3" fill="currentColor" opacity="0.9" />
      <circle cx="14.1" cy="10.4" r="2.2" fill="currentColor" opacity="0.9" />
      <circle cx="17.9" cy="10.4" r="2.2" fill="currentColor" opacity="0.9" />
      <circle cx="21.8" cy="13.2" r="2.3" fill="currentColor" opacity="0.9" />
      <path
        d="M11.1 19.9C11.1 17 13.3 15.2 16 15.2C18.7 15.2 20.9 17 20.9 19.9C20.9 22 19.2 23.1 17.6 22.8C16.8 22.6 15.2 22.6 14.4 22.8C12.8 23.1 11.1 22 11.1 19.9Z"
        fill="currentColor"
      />
    </FlatSvg>
  );
}

export const AVATAR_PRESETS: readonly AvatarPreset[] = [
  {
    id: "preset:chief-fox",
    style: "flat",
    chiefOnly: true,
    surfaceClass: "bg-[#fff1e2] ring-[#2dd4bf]/70 dark:bg-[#2a1d14] dark:ring-[#2dd4bf]/60",
    render: ChiefFoxSvg,
  },
  // Flat cute animals (12)
  {
    id: "preset:animal-fox",
    style: "flat",
    surfaceClass: "bg-[#ffefe3] ring-[#f7d4b8] dark:bg-[#2c1e15] dark:ring-[#4a3120]",
    render: AnimalFoxSvg,
  },
  {
    id: "preset:animal-cat",
    style: "flat",
    surfaceClass: "bg-[#fef4e4] ring-[#f3d9b1] dark:bg-[#2c2215] dark:ring-[#4a3920]",
    render: AnimalCatSvg,
  },
  {
    id: "preset:animal-shiba",
    style: "flat",
    surfaceClass: "bg-[#fdf3de] ring-[#edd7a6] dark:bg-[#2b2214] dark:ring-[#47381f]",
    render: AnimalShibaSvg,
  },
  {
    id: "preset:animal-panda",
    style: "flat",
    surfaceClass: "bg-[#e7f4ee] ring-[#c4e3d4] dark:bg-[#162721] dark:ring-[#244036]",
    render: AnimalPandaSvg,
  },
  {
    id: "preset:animal-owl",
    style: "flat",
    surfaceClass: "bg-[#eeeaf8] ring-[#d5ccec] dark:bg-[#211c30] dark:ring-[#362e4d]",
    render: AnimalOwlSvg,
  },
  {
    id: "preset:animal-rabbit",
    style: "flat",
    surfaceClass: "bg-[#fcebf0] ring-[#f2ccd7] dark:bg-[#2d1a22] dark:ring-[#4a2b38]",
    render: AnimalRabbitSvg,
  },
  {
    id: "preset:animal-capybara",
    style: "flat",
    surfaceClass: "bg-[#f5eee4] ring-[#e3d2bc] dark:bg-[#292017] dark:ring-[#423324]",
    render: AnimalCapybaraSvg,
  },
  {
    id: "preset:animal-penguin",
    style: "flat",
    surfaceClass: "bg-[#e7f2fa] ring-[#c5def0] dark:bg-[#152431] dark:ring-[#233a4e]",
    render: AnimalPenguinSvg,
  },
  {
    id: "preset:animal-bear",
    style: "flat",
    surfaceClass: "bg-[#f6ece3] ring-[#e4cdb9] dark:bg-[#2a1f18] dark:ring-[#443226]",
    render: AnimalBearSvg,
  },
  {
    id: "preset:animal-koala",
    style: "flat",
    surfaceClass: "bg-[#ebf2ee] ring-[#cfe0d7] dark:bg-[#192622] dark:ring-[#2b3f38]",
    render: AnimalKoalaSvg,
  },
  {
    id: "preset:animal-frog",
    style: "flat",
    surfaceClass: "bg-[#eaf5e6] ring-[#cae3c1] dark:bg-[#192917] dark:ring-[#2b4227]",
    render: AnimalFrogSvg,
  },
  {
    id: "preset:animal-otter",
    style: "flat",
    surfaceClass: "bg-[#e5f3f2] ring-[#c1e2df] dark:bg-[#132827] dark:ring-[#21413f]",
    render: AnimalOtterSvg,
  },
  // 8-bit pixel cute animals (8)
  {
    id: "preset:pixel-fox",
    style: "pixel",
    surfaceClass: "bg-[#ffefe3] ring-[#f7d4b8] dark:bg-[#2c1e15] dark:ring-[#4a3120]",
    render: PixelFoxSvg,
  },
  {
    id: "preset:pixel-cat",
    style: "pixel",
    surfaceClass: "bg-[#fef4e4] ring-[#f3d9b1] dark:bg-[#2c2215] dark:ring-[#4a3920]",
    render: PixelCatSvg,
  },
  {
    id: "preset:pixel-shiba",
    style: "pixel",
    surfaceClass: "bg-[#fdf3de] ring-[#edd7a6] dark:bg-[#2b2214] dark:ring-[#47381f]",
    render: PixelShibaSvg,
  },
  {
    id: "preset:pixel-panda",
    style: "pixel",
    surfaceClass: "bg-[#e7f4ee] ring-[#c4e3d4] dark:bg-[#162721] dark:ring-[#244036]",
    render: PixelPandaSvg,
  },
  {
    id: "preset:pixel-owl",
    style: "pixel",
    surfaceClass: "bg-[#eeeaf8] ring-[#d5ccec] dark:bg-[#211c30] dark:ring-[#362e4d]",
    render: PixelOwlSvg,
  },
  {
    id: "preset:pixel-rabbit",
    style: "pixel",
    surfaceClass: "bg-[#fcebf0] ring-[#f2ccd7] dark:bg-[#2d1a22] dark:ring-[#4a2b38]",
    render: PixelRabbitSvg,
  },
  {
    id: "preset:pixel-frog",
    style: "pixel",
    surfaceClass: "bg-[#eaf5e6] ring-[#cae3c1] dark:bg-[#192917] dark:ring-[#2b4227]",
    render: PixelFrogSvg,
  },
  {
    id: "preset:pixel-penguin",
    style: "pixel",
    surfaceClass: "bg-[#e7f2fa] ring-[#c5def0] dark:bg-[#152431] dark:ring-[#233a4e]",
    render: PixelPenguinSvg,
  },
];

export const AVATAR_PRESET_MAP: ReadonlyMap<string, AvatarPreset> = new Map(
  AVATAR_PRESETS.map(preset => [preset.id, preset]),
);

const REGULAR_FLAT_PRESETS: readonly AvatarPreset[] = AVATAR_PRESETS.filter(
  preset => !preset.chiefOnly && preset.style === "flat",
);

const REGULAR_ALL_PRESETS: readonly AvatarPreset[] = AVATAR_PRESETS.filter(
  preset => !preset.chiefOnly,
);

const CHIEF_FOX_PRESET = AVATAR_PRESET_MAP.get("preset:chief-fox")!;

const AGENT_ROLE_RULES: readonly { pattern: RegExp; presetId: AvatarPresetId }[] = [
  { pattern: /\b(chief|operator)\b|领航|总控|接力官/iu, presetId: "preset:chief-fox" },
  { pattern: /\b(architect|system|design)\b|架构|设计/iu, presetId: "preset:animal-owl" },
  { pattern: /\b(frontend|ui|ux|web|css|react|vue)\b|前端|界面/iu, presetId: "preset:animal-cat" },
  { pattern: /\b(backend|api|server|go|golang|rust|java|db|database)\b|后端|服务|数据/iu, presetId: "preset:animal-otter" },
  { pattern: /\b(qa|test|testing|review|reviewer|verify)\b|测试|审查|验收|质量/iu, presetId: "preset:animal-shiba" },
  { pattern: /\b(sec|security|audit|vuln|guard)\b|安全|审计/iu, presetId: "preset:animal-penguin" },
  { pattern: /\b(ops|devops|sre|infra|deploy|release|ci)\b|运维|部署|发布/iu, presetId: "preset:animal-capybara" },
  { pattern: /\b(pm|product|doc|docs|writer|copy)\b|产品|文档|写作/iu, presetId: "preset:animal-rabbit" },
  { pattern: /\b(ai|ml|data|analyst|research)\b|算法|分析|调研/iu, presetId: "preset:animal-panda" },
];

export function hashAvatarSeed(input: string): number {
  let hash = 2166136261;
  for (const ch of input) {
    hash ^= ch.codePointAt(0) ?? 0;
    hash = Math.imul(hash, 16777619);
  }
  return hash >>> 0;
}

export function resolveDefaultAvatarPreset({ name, kind, seed, isChiefOfStaff }: {
  name: string;
  kind: "agent" | "member" | "squad";
  seed?: string;
  isChiefOfStaff?: boolean;
}): AvatarPreset {
  if (isChiefOfStaff) return CHIEF_FOX_PRESET;
  if (kind === "agent") {
    for (const rule of AGENT_ROLE_RULES) {
      if (rule.pattern.test(name)) {
        return AVATAR_PRESET_MAP.get(rule.presetId) ?? CHIEF_FOX_PRESET;
      }
    }
    const pool = REGULAR_ALL_PRESETS;
    return pool[hashAvatarSeed(`agent:${seed || name}`) % pool.length]!;
  }
  const pool = REGULAR_FLAT_PRESETS;
  return pool[hashAvatarSeed(`${kind}:${seed || name}`) % pool.length]!;
}
