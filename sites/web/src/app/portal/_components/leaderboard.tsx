import Link from "next/link";

import { ruledList, sectionTitle } from "~/app/portal/_components/styles";
import { cn } from "~/lib/utils";
import { tierFor } from "~/data/portal";
import type { LeaderboardData } from "~/rpc/shapes-a";

function Board({
  children,
  heading,
  label,
}: {
  children: React.ReactNode;
  heading: boolean;
  label: string;
}) {
  return (
    <section className={heading ? "mt-8" : "mt-2"}>
      {heading && <h2 className={cn(sectionTitle, "mb-3")}>{label}</h2>}
      {children}
    </section>
  );
}

/** Who a row is shown as. A hidden name is never in the payload. */
function displayName(row: { name: string | null; isYou: boolean }) {
  if (row.name) return row.isYou ? `${row.name} (you)` : row.name;
  return row.isYou ? "You (name hidden)" : "Anonymous member";
}

function Standing({
  rank,
  name,
  totalPoints,
  totalEvents,
  isYou,
  compact,
  tiered,
  pinned = false,
}: {
  rank: number;
  name: string;
  totalPoints: number;
  totalEvents: number;
  isYou: boolean;
  /** Name and points only. */
  compact: boolean;
  /** Names each row's tier. */
  tiered: boolean;
  /** Below the visible top N, under its own divider. */
  pinned?: boolean;
}) {
  return (
    <li
      className={cn(
        "flex min-h-13 items-center gap-3 py-2",
        isYou && "bg-dino-pale -mx-2 px-2 font-extrabold",
        pinned && "border-t-navy-deep border-t-2",
      )}
    >
      <span className="text-ink-muted min-w-6 shrink-0 font-bold tabular-nums">
        {rank}
      </span>
      <p className="min-w-0 flex-1 wrap-anywhere">
        {name}
        {!compact && (
          <span className="text-ink-muted block text-[0.8125rem] font-medium">
            {tiered && `${tierFor(totalPoints).name}, `}
            {totalEvents} {totalEvents === 1 ? "event" : "events"}
          </span>
        )}
      </p>
      <span className="text-navy-deep shrink-0 font-extrabold tabular-nums">
        {totalPoints}
        <span className="sr-only"> points</span>
      </span>
    </li>
  );
}

/** The standings as ruled rows. `null` means the board failed to load. */
export function Leaderboard({
  data,
  heading = true,
  label = "Leaderboard",
  compact = false,
  tiered = false,
  emptyMessage,
  footer,
}: {
  data: LeaderboardData | null;
  /** Off where the page or a tab already titles the board. */
  heading?: boolean;
  /** The heading text, and the list's name. */
  label?: string;
  /** Name and points only. */
  compact?: boolean;
  /** Only for all-time points: a tier is earned on those. */
  tiered?: boolean;
  /** Shown when nobody has points; without it an empty board renders nothing. */
  emptyMessage?: string;
  footer?: React.ReactNode;
}) {
  if (!data) {
    return (
      <Board heading={heading} label={label}>
        <p className="text-ink-muted text-body-sm mt-4">
          Leaderboard could not load.{" "}
          <a
            href=""
            className="text-navy-deep inline-flex min-h-11 items-center font-bold underline underline-offset-4"
          >
            Try again
          </a>
        </p>
      </Board>
    );
  }

  const { top, you } = data;

  // Nobody has checked in anywhere yet. An empty board is worse than none.
  if (top.length === 0) {
    if (!emptyMessage) return null;
    return (
      <Board heading={heading} label={label}>
        <p className="text-ink-muted text-body-sm mt-4">{emptyMessage}</p>
        {footer}
      </Board>
    );
  }

  const pinned = you && !top.some((row) => row.isYou) ? you : null;

  return (
    <Board heading={heading} label={label}>
      <ol aria-label={label} className={ruledList}>
        {top.map((row, place) => (
          <Standing
            // Not the rank: tied members share one.
            key={place}
            rank={row.rank}
            name={displayName(row)}
            totalPoints={row.totalPoints}
            totalEvents={row.totalEvents}
            isYou={row.isYou}
            compact={compact}
            tiered={tiered}
          />
        ))}
        {pinned && (
          <Standing
            rank={pinned.rank}
            name="You"
            totalPoints={pinned.totalPoints}
            totalEvents={pinned.totalEvents}
            isYou
            compact={compact}
            tiered={tiered}
            pinned
          />
        )}
      </ol>

      {you === null && (
        <p className="text-ink-muted text-body-sm mt-4">
          Not ranked yet.{" "}
          <Link
            href="/portal/check-in"
            className="text-navy-deep inline-flex min-h-11 items-center font-bold underline underline-offset-4"
          >
            Check in
          </Link>
        </p>
      )}
      {footer}
    </Board>
  );
}
