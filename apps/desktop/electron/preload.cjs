/* global require, window, CustomEvent */
/* eslint-disable @typescript-eslint/no-require-imports */
"use strict";

const { contextBridge, ipcRenderer } = require("electron");

const STATE_CHANNEL = "baton-desktop:state";
const NAVIGATE_CHANNEL = "baton:navigate";

ipcRenderer.on(NAVIGATE_CHANNEL, (_event, target) => {
  window.dispatchEvent(new CustomEvent("baton:navigate", { detail: target }));
});

const bridge = {
  getState() {
    return ipcRenderer.invoke("baton-desktop:get-state");
  },
  subscribe(listener) {
    const handler = (_event, nextState) => {
      listener(nextState);
    };
    ipcRenderer.on(STATE_CHANNEL, handler);
    return () => {
      ipcRenderer.removeListener(STATE_CHANNEL, handler);
    };
  },
  updateConfig(patch) {
    return ipcRenderer.invoke("baton-desktop:update-config", patch);
  },
  pickDirectory() {
    return ipcRenderer.invoke("baton-desktop:pick-directory");
  },
  openPath(targetPath) {
    return ipcRenderer.invoke("baton-desktop:open-path", targetPath);
  },
  restartDaemon() {
    return ipcRenderer.invoke("baton-desktop:restart-daemon");
  },
  checkForUpdates() {
    return ipcRenderer.invoke("baton-desktop:check-for-updates");
  },
  downloadUpdate() {
    return ipcRenderer.invoke("baton-desktop:download-update");
  },
  quitAndInstallUpdate() {
    return ipcRenderer.invoke("baton-desktop:quit-and-install-update");
  },
};

contextBridge.exposeInMainWorld("batonDesktop", bridge);
