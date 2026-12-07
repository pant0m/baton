import { useId } from "react";
import { t, useLanguage } from "../i18n";

/**
 * Baton's mark and name. The mark is traced from the desktop app icon
 * (`apps/desktop/resources/icon.png`, tile at 40–472 of 512) and keeps its own colours:
 * the dark tile reads on light surfaces, and the hairline edge keeps it apart from dark ones.
 */
export function BrandLockup({ className = "" }: { className?: string }) {
  useLanguage();
  const gradientId = useId();
  const name = t("appName");
  return (
    <div role="img" aria-label={name} className={`flex items-center gap-2.5 ${className}`.trim()}>
      <svg aria-hidden="true" viewBox="0 0 432 432" className="size-7 shrink-0">
        <defs>
          <linearGradient id={gradientId} x1="0" y1="0" x2="1" y2="1">
            <stop offset="0" stopColor="#161823" />
            <stop offset="1" stopColor="#242943" />
          </linearGradient>
        </defs>
        <rect width="432" height="432" rx="102" fill={`url(#${gradientId})`} />
        <rect x="2.5" y="2.5" width="427" height="427" rx="99.5" fill="none" stroke="#ffffff" strokeOpacity="0.17"
          strokeWidth="1" vectorEffect="non-scaling-stroke" />
        <path fill="#6063E8" d="M224.6 150H259.6L208.4 283H173.4Z" />
        <rect x="91" y="127" width="190" height="46" rx="23" fill="#F8FAFC" />
        <rect x="152" y="260" width="190" height="46" rx="23" fill="#F8FAFC" />
      </svg>
      <span className="text-heading font-semibold tracking-tight text-ink">{name}</span>
    </div>
  );
}
