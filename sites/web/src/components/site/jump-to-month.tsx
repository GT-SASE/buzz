"use client";

import Link from "next/link";
import { useSyncExternalStore } from "react";

import { eventMonthPath } from "~/app/portal/_lib/paths";
import { monthKeyOf, monthLabel, type MonthKey } from "~/lib/event-time";

/** Nothing to listen to: the clock is read on each render. */
const noSubscribe = () => () => undefined;

const visitorMonth = () => monthKeyOf(new Date());

/**
 * The link from another month to the current one. The events pages are cached
 * and served stale first, so the month the server rendered with can be last
 * month. Hydration reads that one (`serverMonth`) so the markup matches, then
 * the visitor's clock takes over.
 */
export function JumpToMonth({
  shown,
  serverMonth,
}: {
  shown: MonthKey;
  serverMonth: MonthKey;
}) {
  const current = useSyncExternalStore(
    noSubscribe,
    visitorMonth,
    () => serverMonth,
  );
  if (current === shown) return null;
  return (
    <Link
      href={eventMonthPath(current)}
      className="text-navy decoration-gold-bright hover:text-gold-ink active:text-navy-deep text-eyebrow tracking-caps mt-1 inline-flex min-h-11 items-center font-semibold uppercase underline decoration-2 underline-offset-4"
    >
      Jump to {monthLabel(current)}
    </Link>
  );
}
