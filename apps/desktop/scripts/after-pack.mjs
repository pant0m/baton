import { execFileSync } from "node:child_process";
import console from "node:console";
import { existsSync } from "node:fs";
import { join } from "node:path";
import process from "node:process";

export default async function afterPack(context) {
  if (context.electronPlatformName !== "darwin" || process.platform !== "darwin") {
    return;
  }
  // When a real Apple Developer ID certificate is supplied via CSC_LINK, let
  // electron-builder perform official Developer ID signing and notarization.
  if (process.env.CSC_LINK) {
    return;
  }

  const productFilename = context.packager.appInfo.productFilename;
  const appPath = join(context.appOutDir, `${productFilename}.app`);
  const sidecarPath = join(appPath, "Contents", "Resources", "bin", "baton");

  console.log(`Applying ad-hoc macOS signature to ${appPath}...`);
  if (existsSync(sidecarPath)) {
    execFileSync("codesign", ["--force", "--sign", "-", sidecarPath], { stdio: "inherit" });
  }
  execFileSync("codesign", ["--force", "--deep", "--sign", "-", appPath], { stdio: "inherit" });
}
