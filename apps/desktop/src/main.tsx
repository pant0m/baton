import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import "./globals.css";
import { Providers, syncInitialThemeFromStorage } from "./providers";
import { DesktopRouter } from "./router";

syncInitialThemeFromStorage();

const rootElement = document.getElementById("root");
if (!rootElement) {
  throw new Error("Missing #root mount element");
}

createRoot(rootElement).render(
  <StrictMode>
    <Providers>
      <DesktopRouter />
    </Providers>
  </StrictMode>,
);
