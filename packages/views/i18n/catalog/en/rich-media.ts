import type { richMediaMessages } from "../rich-media";

export const richMediaMessagesEn = {
  richMediaDiagramTab: "Diagram",
  richMediaCodeTab: "Code",
  richMediaPreviewTab: "Preview",
  richMediaZoomOut: "Zoom out",
  richMediaZoomReset: "Reset zoom",
  richMediaZoomIn: "Zoom in",
  richMediaFullscreen: "Fullscreen",
  richMediaFullscreenPreview: "Fullscreen preview",
  richMediaCloseFullscreen: "Exit fullscreen",
  richMediaCopySource: "Copy source",
  richMediaCopied: "Copied",
  richMediaMermaidTitle: "Mermaid diagram",
  richMediaMermaidFallbackUnsupported: "Unsupported diagram syntax; showing source code",
  richMediaMermaidFallbackOversized: "Diagram exceeds safe rendering limits; showing source code",
  richMediaViewportAuto: "Auto",
  richMediaViewportDesktop: "Desktop",
  richMediaViewportMobile: "Mobile 375px",
  richMediaReloadSandbox: "Reload sandbox",
  richMediaSandboxTitle: "HTML sandbox preview",
} satisfies Record<keyof typeof richMediaMessages, string>;
