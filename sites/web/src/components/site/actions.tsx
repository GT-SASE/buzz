import { ArrowRight } from "lucide-react";
import Link from "next/link";

import { Button as UiButton } from "~/components/ui/button";
import { cn } from "~/lib/utils";

/** In-app paths route through <Link>; mail/tel/off-site targets stay <a>. */
function isRouterHref(href: string, external: boolean) {
  return !external && href.startsWith("/");
}

/**
 * The lanyard system's two action shapes: a pill for the one primary action,
 * a word on a rule for everything quieter. Layered onto the Watermelon Button
 * so it keeps the shared focus ring, disabled handling, and icon sizing.
 */
const actionVariants = {
  /** The one primary action on a light ground. Invisible on navy — use `solid`. */
  primary: "bg-navy text-white hover:bg-navy-deep hover:text-white",
  /** The same weight on a navy ground. */
  solid: "bg-gold-bright text-navy hover:bg-gold",
  /** The quiet action: a word on a gold rule that darkens on hover. No box. */
  outline:
    "text-navy border-b-2 border-gold-bright hover:border-navy rounded-none bg-transparent px-0 pb-1.5 -mb-1.5 hover:bg-transparent",
  /** The same, on a navy ground. */
  ghost:
    "text-white border-b-2 border-white/35 hover:border-gold-bright hover:text-gold-bright rounded-none bg-transparent px-0 pb-1.5 -mb-1.5 hover:bg-transparent",
} as const;

type ActionVariant = keyof typeof actionVariants;

export function Button({
  href,
  children,
  variant = "primary",
  external = false,
  className,
}: {
  href: string;
  children: React.ReactNode;
  variant?: ActionVariant;
  external?: boolean;
  className?: string;
}) {
  const boxed = variant === "primary" || variant === "solid";
  const content = (
    <>
      {children}
      {external && <span className="sr-only"> (opens in a new tab)</span>}
      {variant === "primary" && (
        <ArrowRight className="size-4 shrink-0 transition-transform duration-300 group-hover:translate-x-1" />
      )}
    </>
  );

  return (
    <UiButton
      asChild
      variant="ghost"
      size="lg"
      className={cn(
        "group text-body h-auto gap-3 font-bold [font-stretch:112%] transition duration-200 max-sm:min-w-0 max-sm:shrink max-sm:whitespace-normal",
        boxed ? "rounded-full px-7 py-4" : "min-h-11 items-end py-3",
        actionVariants[variant],
        className,
      )}
    >
      {isRouterHref(href, external) ? (
        <Link href={href}>{content}</Link>
      ) : (
        <a
          href={href}
          {...(external
            ? { target: "_blank", rel: "noopener noreferrer" }
            : {})}
        >
          {content}
        </a>
      )}
    </UiButton>
  );
}

/**
 * Inline "read more" link with an arrow that slides on hover. A `download` link
 * is a plain `<a>`: a file is not a page, so it must not be routed or prefetched.
 */
export function TextLink({
  href,
  children,
  tone = "navy",
  external = false,
  download = false,
  className,
}: {
  href: string;
  children: React.ReactNode;
  tone?: "navy" | "gold";
  external?: boolean;
  download?: boolean;
  className?: string;
}) {
  const classes = cn(
    "group text-body-sm inline-flex min-h-11 items-center gap-2 py-3 font-semibold",
    tone === "gold" ? "text-gold-bright" : "text-navy",
    className,
  );
  const content = (
    <>
      {children}
      {external && <span className="sr-only"> (opens in a new tab)</span>}
      {download && <span className="sr-only"> (downloads a file)</span>}
      <ArrowRight className="size-4 shrink-0 transition-transform duration-300 group-hover:translate-x-1" />
    </>
  );

  if (isRouterHref(href, external) && !download) {
    return (
      <Link href={href} className={classes}>
        {content}
      </Link>
    );
  }

  return (
    <a
      href={href}
      className={classes}
      {...(download ? { download: true } : {})}
      {...(external ? { target: "_blank", rel: "noopener noreferrer" } : {})}
    >
      {content}
    </a>
  );
}
