import { ArrowRight } from "lucide-react";
import Link from "next/link";

import { JumpLink } from "~/components/site/jump-link";
import { Button as UiButton } from "~/components/ui/button";
import { cn } from "~/lib/utils";

/** In-app paths route through <Link>; mail/tel/off-site targets stay <a>. */
function isRouterHref(href: string, external: boolean) {
  return !external && href.startsWith("/");
}

/**
 * The lanyard system's action shapes: a pill for the one primary action, a
 * framed pill for the others beside it.
 * Layered onto the Watermelon Button so it keeps the shared focus ring,
 * disabled handling, and icon sizing.
 */
const actionVariants = {
  /** The one primary action on a light ground. Invisible on navy — use `solid`. */
  primary:
    "bg-navy text-white hover:bg-navy-deep hover:text-white active:bg-navy-deep motion-safe:active:scale-[0.98]",
  /** The same weight on a navy ground. */
  solid:
    "bg-gold-bright text-navy hover:bg-gold hover:text-navy active:bg-gold focus-visible:outline-white! motion-safe:active:scale-[0.98]",
  /** A second action on a gold or white ground, where a gold rule is lost. */
  frame:
    "border-2 border-navy-deep bg-transparent px-6.5 py-3.5 text-navy-deep hover:bg-navy-deep hover:text-white active:bg-navy active:text-white motion-safe:active:scale-[0.98]",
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
        // With an arrow the sides are uneven, so the words and the arrow look
        // centred. Without these the base button narrows to 16px. Under 368px
        // there is no room for that: the label would take two lines.
        "group text-body h-auto gap-3 rounded-full px-7 py-4 font-bold [font-stretch:112%] transition-[color,background-color,border-color,transform,opacity] duration-200 max-sm:min-w-0 max-sm:shrink max-sm:whitespace-normal max-[23rem]:gap-2 max-[23rem]:px-4 max-[23rem]:[font-stretch:100%] min-[23rem]:has-[>svg]:pr-5.5 min-[23rem]:has-[>svg]:pl-6.5",
        actionVariants[variant],
        className,
      )}
    >
      {isRouterHref(href, external) ? (
        <Link href={href}>{content}</Link>
      ) : href.startsWith("#") ? (
        <JumpLink href={href}>{content}</JumpLink>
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
