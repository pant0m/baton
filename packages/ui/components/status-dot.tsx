export type StatusDotTone = "online" | "offline" | "busy" | "warning";

const dotClasses: Record<StatusDotTone, string> = {
  online: "bg-online",
  offline: "bg-control-border",
  busy: "bg-action",
  warning: "bg-warning-ink",
};

export function StatusDot({ tone, pulse = false, label, className = "" }: {
  tone: StatusDotTone;
  pulse?: boolean;
  label?: string;
  className?: string;
}) {
  return (
    <span className={`relative inline-flex size-2 shrink-0 items-center justify-center ${className}`}
      role={label ? "status" : undefined} aria-label={label}>
      {pulse && <span aria-hidden="true" className={`absolute inline-flex size-full animate-ping rounded-full opacity-60 motion-reduce:animate-none ${dotClasses[tone]}`} />}
      <span aria-hidden="true" className={`relative inline-flex size-2 rounded-full ${dotClasses[tone]}`} />
    </span>
  );
}
