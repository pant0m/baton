import type { ComponentProps } from "react";

export type ButtonVariant = "primary" | "secondary" | "ghost";
export type ButtonSize = "sm" | "md";

type ButtonProps = ComponentProps<"button"> & {
  variant?: ButtonVariant;
  size?: ButtonSize;
  loading?: boolean;
};

const variantClassNames: Record<ButtonVariant, string> = {
  primary: "bg-action text-on-action shadow-xs enabled:hover:bg-action-hover",
  secondary: "border border-divider bg-surface text-ink shadow-xs enabled:hover:border-border-strong enabled:hover:bg-surface-subtle",
  ghost: "bg-transparent text-muted enabled:hover:bg-surface-subtle enabled:hover:text-ink",
};

// min-height (not a fixed height) keeps multi-line labels and caller size overrides working.
const sizeClassNames: Record<ButtonSize, string> = {
  md: "min-h-8 px-3 py-1 text-[13px]",
  sm: "min-h-7 px-2.5 py-0.5 text-caption",
};

export function buttonClassName({ variant = "primary", size = "md" }: Pick<ButtonProps, "variant" | "size"> = {}) {
  return "inline-flex shrink-0 cursor-pointer items-center justify-center gap-1.5 rounded-control font-medium leading-5 transition-colors "
    + "focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-action disabled:cursor-not-allowed disabled:opacity-50 "
    + `${sizeClassNames[size]} ${variantClassNames[variant]}`;
}

export function Button({
  variant = "primary", size = "md", loading = false, disabled, type = "button", className = "", children, ...props
}: ButtonProps) {
  return (
    <button {...props} type={type} disabled={disabled || loading} aria-busy={loading || undefined}
      className={`${buttonClassName({ variant, size })} ${className}`}>
      {loading && <span aria-hidden="true" className="size-3 animate-spin rounded-spinner border-2 border-current border-r-transparent motion-reduce:animate-none" />}
      {children}
    </button>
  );
}
