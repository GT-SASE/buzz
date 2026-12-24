"use client";

import Link from "next/link";

/**
 * A link to a place on this page. A plain hash link leaves a history entry the
 * router ignores, so Back sticks; `<Link>` keeps Back working but leaves the
 * keyboard where it was, so this moves focus to the target as the browser would.
 */
export function JumpLink({
  href,
  ...props
}: Omit<React.ComponentProps<typeof Link>, "href" | "onClick"> & {
  href: string;
}) {
  return (
    <Link
      {...props}
      href={href}
      onClick={() => {
        const target = document.getElementById(href.slice(1));
        if (!target) return;
        target.tabIndex = -1;
        target.dataset.jumpTarget = "";
        target.focus({ preventScroll: true });
      }}
    />
  );
}
