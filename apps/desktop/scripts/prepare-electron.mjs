import { copyFileSync, existsSync, mkdirSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { generateDesktopIcons } from "./generate-icons.mjs";

const desktopRoot = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const preloadSrc = join(desktopRoot, "electron", "preload.cjs");
const distElectronDir = join(desktopRoot, "dist-electron");
const preloadDest = join(distElectronDir, "preload.cjs");
const resourcesDir = join(desktopRoot, "resources");

mkdirSync(distElectronDir, { recursive: true });
copyFileSync(preloadSrc, preloadDest);

if (!existsSync(join(resourcesDir, "icon.png")) || !existsSync(join(resourcesDir, "trayTemplate.png"))) {
  generateDesktopIcons(resourcesDir);
}
