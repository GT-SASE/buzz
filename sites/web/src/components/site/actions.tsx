import { ArrowRight } from "lucide-react";
import Link from "next/link";

import { Button as UiButton } from "~/components/ui/button";
import { cn } from "~/lib/utils";

/**
 * In-app paths and in-page anchors route through <Link>; mail/tel/off-site
 * targets stay <a>. A plain hash link leaves a history entry the router
 * ignores, so Back sticks.
 */
function isRouterHref(href: string, external: boolean) {
  return !external && (href.startsWith("/") || href.startsWith("#"));
}

/**
 * The lanyard system's action shapes: a pill for the one primary action, a
 * framed pill for a second one beside it, a word on a rule for the rest.
 * Layered onto the Watermelon Button so it keeps the shared focus ring,
 * disabled handling, and icon sizing.
 */
const actionVariants = {
  /** The one primary action on a light ground. Invisible on navy — use `solid`. */
  primary:
    "bg-navy text-white hover:bg-navy-deep hover:text-white active:bg-navy-deep motion-safe:active:scale-[0.98]",
  /** The same weight on a navy ground. */
  solid:
    "bg-gold-bright text-navy hover:bg-gold hover:text-navy active:bg-gold motion-safe:active:scale-[0.98]",
  /** A second action on a gold or white ground, where a gold rule is lost. */
  frame:
    "border-2 border-navy-deep bg-transparent px-6.5 py-3.5 text-navy-deep hover:bg-navy-deep hover:text-white active:bg-navy active:text-white motion-safe:active:scale-[0.98]",
  /** The quiet action: a word on a gold rule that darkens on hover. No box. */
  outline:
    "text-navy border-b-2 border-gold-bright hover:border-navy hover:text-navy-deep active:border-navy-deep active:opacity-80 rounded-none bg-transparent px-0 pb-1.5 -mb-1.5 hover:bg-transparent",
  /** The same, on a navy ground. */
  ghost:
    "text-white border-b-2 border-white/35 hover:border-gold-bright hover:text-gold-bright active:opacity-80 rounded-none bg-transparent px-0 pb-1.5 -mb-1.5 hover:bg-transparent",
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
  const boxed = variant !== "outline" && variant !== "ghost";
  const content = (
    <>
      {children}
      {external && <span className="sr-only"> (opens in a new tab)</span>}
      {variant === "primary" && (
        <ArrowRight
          aria-hidden="true"
          className="size-4 shrink-0 transition-transform duration-300 motion-safe:group-hover:translate-x-1 motion-safe:group-focus-visible:translate-x-1"
        />
      )}
    </>
  );

  return (
    <UiButton
      asChild
      variant="ghost"
      size="lg"
      className={cn(
        "group text-body h-auto gap-3 font-bold [font-stretch:112%] transition-[color,background-color,border-color,transform,opacity] duration-200 max-sm:min-w-0 max-sm:shrink max-sm:whitespace-normal",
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
 * Inline "read more" link with an arrow that slides on hover. A `plain` link is
 * a bare `<a>` that is not routed or prefetched: for an address that is a file
 * Go serves, not a page of this app, which a prefetch would send to Go with RSC
 * headers.
 */
export function TextLink({
  href,
  children,
  tone = "navy",
  external = false,
  plain = false,
  className,
}: {
  href: string;
  children: React.ReactNode;
  tone?: "navy" | "gold";
  external?: boolean;
  plain?: boolean;
  className?: string;
}) {
  const classes = cn(
    "group text-body-sm inline-flex min-h-11 items-center gap-2 rounded-sm py-3 font-semibold underline-offset-4 transition-colors hover:underline",
    tone === "gold"
      ? "text-gold-bright hover:text-white active:text-white/85"
      : "text-navy hover:text-gold-ink active:text-navy-deep",
    className,
  );
  const content = (
    <>
      {children}
      {external && <span className="sr-only"> (opens in a new tab)</span>}
      <ArrowRight
        aria-hidden="true"
        className="size-4 shrink-0 transition-transform duration-300 motion-safe:group-hover:translate-x-1 motion-safe:group-focus-visible:translate-x-1"
      />
    </>
  );

  if (isRouterHref(href, external) && !plain) {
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
      {...(external ? { target: "_blank", rel: "noopener noreferrer" } : {})}
    >
      {content}
    </a>
  );
}
