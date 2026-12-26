export const adminEventFilters = [
  "Open",
  "Upcoming",
  "Past",
  "Archived",
  "All",
] as const;
export type AdminEventFilter = (typeof adminEventFilters)[number];

type RankableEvent = {
  startsAt: Date;
  archivedAt: Date | null;
  isPast: boolean;
  checkInEnabled: boolean;
  notYetOpen: boolean;
};

/** A member can check in to it now. The server decides each part. */
export function isCheckInOpen(event: RankableEvent) {
  return (
    event.archivedAt === null &&
    !event.isPast &&
    event.checkInEnabled &&
    !event.notYetOpen
  );
}

const soonestFirst = <T extends RankableEvent>(events: T[]) =>
  [...events].sort((a, b) => a.startsAt.getTime() - b.startsAt.getTime());

/**
 * Open is the next door: soonest first, as Upcoming is, which leaves out what
 * is open now. Past / archived / all keep the newest date at the top so last
 * week's GBM is not buried under 2024.
 */
export function visibleEvents<T extends RankableEvent>(
  events: T[],
  filter: AdminEventFilter,
): T[] {
  const filtered = events.filter((event) => {
    const archived = event.archivedAt !== null;
    if (filter === "Archived") return archived;
    if (filter === "All") return true;
    if (archived) return false;
    if (filter === "Past") return event.isPast;
    if (filter === "Upcoming" && isCheckInOpen(event)) return false;
    return !event.isPast;
  });

  const sorted = soonestFirst(filtered);
  return filter === "Open" || filter === "Upcoming" ? sorted : sorted.reverse();
}

/**
 * The page's three parts: what is open for check-in, what is ahead (soonest
 * first) and what has been (latest first).
 */
export function groupEvents<T extends RankableEvent>(events: T[]) {
  const sorted = soonestFirst(events);
  return {
    open: sorted.filter(isCheckInOpen),
    upcoming: sorted.filter((e) => !e.isPast && !isCheckInOpen(e)),
    past: sorted.filter((e) => e.isPast).reverse(),
  };
}
