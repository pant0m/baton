import { t } from "../i18n";

/**
 * A button showing an attached image that opens it at full size. In a body it takes its own line; in a row it is a
 * fixed-size tile.
 */
export function ImageThumbnail({ src, alt, onOpen, layout = "block" }: {
  src: string;
  alt: string;
  onOpen: () => void;
  layout?: "block" | "tile";
}) {
  const label = t("markdownImageOpen", { name: alt || t("markdownImage") });
  return <button type="button" aria-label={label} title={label} onClick={onOpen}
    className={`cursor-zoom-in rounded-control focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action ${
      layout === "block" ? "my-1 block w-fit max-w-full" : "block"}`}>
    <img src={src} alt={alt} loading="lazy" className={layout === "block"
      ? "max-h-48 max-w-full rounded-control border border-divider object-contain"
      : "size-20 rounded-control border border-divider object-cover"} />
  </button>;
}
