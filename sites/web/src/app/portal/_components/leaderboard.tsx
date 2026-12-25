import Link from "next/link";

import { sectionTitle } from "~/app/portal/_components/styles";
import {
  Table,
  TableBody,
  TableCaption,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "~/components/ui/table";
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
    <section className={heading ? "mt-10" : "mt-6"}>
      {heading && (
        <h2
          className={cn(sectionTitle, "border-navy-deep border-b-[3px] pb-2")}
        >
          {label}
        </h2>
      )}
      {children}
    </section>
  );
}

/** Who a row is shown as. A hidden name is never in the payload. */
function displayName(row: { name: string | null; isYou: boolean }) {
  if (row.name) return row.name;
  return row.isYou ? "You (name hidden)" : "Anonymous member";
}

function Standing({
  rank,
  name,
  totalPoints,
  totalEvents,
  isYou,
  pinned = false,
}: {
  rank: number;
  name: string;
  totalPoints: number;
  totalEvents: number;
  isYou: boolean;
  /** Below the visible top N, under its own divider. */
  pinned?: boolean;
}) {
  const rankName = tierFor(totalPoints).name;

  return (
    <TableRow
      className={cn(
        isYou && "bg-dino-pale hover:bg-dino-pale",
        // On the cells, not the row: TableBody carries
        // `[&_tr:last-child]:border-0`, which outranks a border set here and
        // the pinned row is always last.
        pinned && "[&>td]:border-navy-deep [&>td]:border-t-[3px]",
      )}
    >
      <TableCell className="font-poster text-gold-ink px-1 py-3 text-xl tabular-nums">
        {rank}
      </TableCell>
      <TableCell
        className={cn(
          "text-navy-deep px-0 py-3 whitespace-normal",
          isYou ? "font-extrabold" : "font-semibold",
        )}
      >
        {isYou && !pinned && <span className="sr-only">Your rank. </span>}
        {name}
        <span className="text-ink-muted mt-0.5 block text-xs font-medium">
          {rankName}
        </span>
      </TableCell>
      <TableCell className="text-ink-muted text-body-sm px-0 py-3 text-right tabular-nums">
        {totalEvents}
      </TableCell>
      <TableCell
        className={cn(
          "font-poster text-navy-deep px-1 py-3 text-right text-xl tabular-nums",
        )}
      >
        {totalPoints}
      </TableCell>
    </TableRow>
  );
}

/** `null` means the board failed to load. */
export function Leaderboard({
  data,
  heading = true,
  label = "Leaderboard",
  emptyMessage,
  footer,
}: {
  data: LeaderboardData | null;
  /** Off where the page already titles the board. */
  heading?: boolean;
  /** The heading text, when the board is not the default one. */
  label?: string;
  /** Shown when nobody has points; without it an empty board renders nothing. */
  emptyMessage?: string;
  footer?: React.ReactNode;
}) {
  if (!data) {
    return (
      <Board heading={heading} label={label}>
        <p className="text-ink-muted text-body-sm mt-4">
          Leaderboard could not be loaded.{" "}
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
      <ul className="divide-navy-deep border-navy-deep divide-y-2 border-b-2 md:hidden">
        {top.map((row) => (
          <li
            key={row.rank}
            className={cn(
              "grid grid-cols-[minmax(1.75rem,max-content)_minmax(0,1fr)_auto] items-baseline gap-3 px-2 py-3",
              row.isYou && "bg-dino-pale hover:bg-dino-pale",
            )}
          >
            <span className="font-poster text-gold-ink text-xl tabular-nums">
              {row.rank}
            </span>
            <p className="min-w-0 wrap-anywhere">
              <span
                className={cn(
                  "text-navy-deep",
                  row.isYou ? "font-extrabold" : "font-semibold",
                )}
              >
                {row.isYou && row.name ? `${row.name} (you)` : displayName(row)}
                <span className="text-ink-muted ml-2 text-xs font-medium">
                  {tierFor(row.totalPoints).name}
                </span>
              </span>
            </p>
            <p className="font-poster text-navy-deep shrink-0 text-right text-xl tabular-nums">
              {row.totalPoints}
              <span className="text-ink-muted block font-sans text-xs font-medium tracking-normal normal-case">
                {row.totalEvents} {row.totalEvents === 1 ? "event" : "events"}
              </span>
            </p>
          </li>
        ))}
        {pinned && (
          <li className="border-navy-deep bg-dino-pale grid grid-cols-[minmax(1.75rem,max-content)_minmax(0,1fr)_auto] items-baseline gap-3 border-t-[3px] px-2 py-3">
            <span className="font-poster text-gold-ink text-xl tabular-nums">
              {pinned.rank}
            </span>
            <p className="text-navy-deep min-w-0 font-extrabold">You</p>
            <p className="font-poster text-navy-deep shrink-0 text-right text-xl tabular-nums">
              {pinned.totalPoints}
              <span className="text-ink-muted block font-sans text-xs font-medium tracking-normal normal-case">
                {pinned.totalEvents}{" "}
                {pinned.totalEvents === 1 ? "event" : "events"}
              </span>
            </p>
          </li>
        )}
      </ul>

      <div className="hidden md:block">
        <Table label="Chapter leaderboard">
          <TableCaption className="sr-only">
            Members ranked by the points they have earned.
          </TableCaption>
          <TableHeader>
            <TableRow className="hover:bg-transparent">
              <TableHead className="w-14 px-1">Rank</TableHead>
              <TableHead className="px-0">Member</TableHead>
              <TableHead className="px-0 text-right">Events</TableHead>
              <TableHead className="px-1 text-right">Points</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {top.map((row) => (
              <Standing
                key={row.rank}
                rank={row.rank}
                name={displayName(row)}
                totalPoints={row.totalPoints}
                totalEvents={row.totalEvents}
                isYou={row.isYou}
              />
            ))}
            {pinned && (
              <Standing
                rank={pinned.rank}
                name="You"
                totalPoints={pinned.totalPoints}
                totalEvents={pinned.totalEvents}
                isYou
                pinned
              />
            )}
          </TableBody>
        </Table>
      </div>

      {you === null && (
        <p className="text-ink-muted text-body-sm mt-4">
          You are not on the board yet.{" "}
          <Link
            href="/portal/check-in"
            className="text-navy-deep inline-flex min-h-11 items-center font-bold underline underline-offset-4"
          >
            Check in at your next event
          </Link>{" "}
          and you will appear here.
        </p>
      )}
      {footer}
    </Board>
  );
}
