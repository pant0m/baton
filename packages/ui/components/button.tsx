import type { ComponentProps } from "react";

type ButtonProps = ComponentProps<"button"> & {
  variant?: "primary" | "ghost";
  loading?: boolean;
};

export function Button({
  variant = "primary", loading = false, disabled, type = "button", className = "", children, ...props
}: ButtonProps) {
  const appearance = variant === "primary"
    ? "bg-action text-on-action hover:bg-action-hover"
    : "bg-transparent text-action hover:bg-info-surface";
  return (
    <button {...props} type={type} disabled={disabled || loading} aria-busy={loading || undefined}
      className={`inline-flex min-h-10 items-center justify-center gap-2 rounded-control px-4 py-2 text-body font-medium disabled:opacity-60 ${appearance} ${className}`}>
      {loading && <span aria-hidden="true" className="size-3 animate-spin rounded-spinner border-2 border-current border-r-transparent motion-reduce:animate-none" />}
      {children}
    </button>
  );
}
