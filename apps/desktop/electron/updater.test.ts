import assert from "node:assert/strict";
import { EventEmitter } from "node:events";
import { describe, it } from "node:test";
import type { AppUpdater as ElectronAutoUpdater } from "electron-updater";
import {
  DesktopUpdater,
  isCodeSignatureValidationError,
  releaseUrlForVersion,
  resolveMacAppBundlePath,
} from "./updater.ts";

class FakeAutoUpdater extends EventEmitter {
  autoDownload = false;
  autoInstallOnAppQuit = false;
  checkCalls = 0;
  downloadCalls = 0;
  installCalls = 0;
  nextDownloadError: Error | null = null;

  async checkForUpdates() {
    this.checkCalls += 1;
    return null;
  }

  async downloadUpdate() {
    this.downloadCalls += 1;
    if (this.nextDownloadError) {
      const err = this.nextDownloadError;
      this.nextDownloadError = null;
      throw err;
    }
    return [];
  }

  quitAndInstall() {
    this.installCalls += 1;
  }
}

describe("DesktopUpdater unsigned macOS handling", () => {
  it("parses bundle paths, signature errors, and release URLs", () => {
    assert.equal(
      resolveMacAppBundlePath("/Applications/Baton.app/Contents/MacOS/Baton"),
      "/Applications/Baton.app",
    );
    assert.equal(resolveMacAppBundlePath("/usr/local/bin/baton"), null);

    assert.equal(
      isCodeSignatureValidationError(
        "Code signature at URL file:///Users/alice/Library/Caches/dev.baton.desktop.ShipIt/update.NyfTq0b/Baton.app/ did not pass validation: 代码未能满足指定的代码要求",
      ),
      true,
    );
    assert.equal(isCodeSignatureValidationError("Network timeout"), false);

    assert.equal(
      releaseUrlForVersion("0.4.1"),
      "https://github.com/pant0m/baton/releases/tag/v0.4.1",
    );
    assert.equal(
      releaseUrlForVersion("v0.4.1"),
      "https://github.com/pant0m/baton/releases/tag/v0.4.1",
    );
    assert.equal(
      releaseUrlForVersion(null),
      "https://github.com/pant0m/baton/releases/latest",
    );
  });

  it("disables autoDownload and opens release page on unsigned macOS builds", async () => {
    const fake = new FakeAutoUpdater();
    const opened: string[] = [];

    const updater = new DesktopUpdater({
      currentVersion: "0.4.0",
      isPackaged: true,
      autoUpdateApp: true,
      platform: "darwin",
      manualDownloadRequired: true,
      autoUpdaterFactory: () => fake as unknown as ElectronAutoUpdater,
      onOpenExternal: (url) => {
        opened.push(url);
      },
    });

    updater.start();
    assert.equal(fake.autoDownload, false);
    assert.equal(fake.autoInstallOnAppQuit, false);

    updater.setAutoUpdate(true);
    assert.equal(fake.autoDownload, false);

    fake.emit("update-available", { version: "0.4.1" });
    assert.deepEqual(updater.getState(), {
      status: "available",
      currentVersion: "0.4.0",
      latestVersion: "0.4.1",
      downloadPercent: null,
      checkedAt: updater.getState().checkedAt,
      error: null,
      manualDownloadRequired: true,
      releaseUrl: "https://github.com/pant0m/baton/releases/tag/v0.4.1",
    });

    const afterDownload = await updater.downloadUpdate();
    assert.equal(fake.downloadCalls, 0);
    assert.deepEqual(opened, ["https://github.com/pant0m/baton/releases/tag/v0.4.1"]);
    assert.equal(afterDownload.status, "available");
    assert.equal(afterDownload.error, null);

    await updater.quitAndInstall();
    assert.equal(fake.installCalls, 0);
    updater.stop();
  });

  it("falls back cleanly to manual download when ShipIt rejects code signature on macOS", async () => {
    const fake = new FakeAutoUpdater();
    const updater = new DesktopUpdater({
      currentVersion: "0.2.1",
      isPackaged: true,
      autoUpdateApp: true,
      platform: "darwin",
      manualDownloadRequired: false,
      autoUpdaterFactory: () => fake as unknown as ElectronAutoUpdater,
    });

    updater.start();
    assert.equal(fake.autoDownload, true);

    fake.emit("update-available", { version: "0.4.1" });
    assert.equal(updater.getState().status, "downloading");

    fake.emit(
      "error",
      new Error(
        "Code signature at URL file:///Users/alice/Library/Caches/dev.baton.desktop.ShipIt/update.NyfTq0b/Baton.app/ did not pass validation: 代码未能满足指定的代码要求",
      ),
    );

    const state = updater.getState();
    assert.equal(state.status, "available");
    assert.equal(state.error, null);
    assert.equal(state.manualDownloadRequired, true);
    assert.equal(state.releaseUrl, "https://github.com/pant0m/baton/releases/tag/v0.4.1");
    assert.equal(fake.autoDownload, false);
    assert.equal(fake.autoInstallOnAppQuit, false);
    updater.stop();
  });
});
