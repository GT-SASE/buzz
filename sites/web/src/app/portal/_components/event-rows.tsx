import { ArrowRight } from "lucide-react";
import Link from "next/link";

import { emptyPanel, sectionTitle } from "~/app/portal/_components/styles";
import { formatEventTime } from "~/app/portal/_lib/format";
import { Badge } from "~/components/ui/badge";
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

export type EventRow = {
  key: string;
  title: string;
  at: Date;
  location: string | null;
  points: number;
  /** Already attended — shown instead of the points a check-in would earn. */
  done?: boolean;
  note?: string | null;
  /** Makes the phone card a link; ignored once the row is done. */
  href?: string;
};

/**
 * Events as a table: date and points sit in fixed columns so they compare down
 * the page, and stay legible when there are twenty of them.
 */
export function EventRows({
  title,
  count,
  rows,
  empty,
  totalCount,
}: {
  title: string;
  count?: string;
  rows: EventRow[];
  empty: React.ReactNode;
  /** True total when the caller knows it; the rows may be a capped slice of it. */
  totalCount?: number;
}) {
  const truncated =
    totalCount !== undefined && rows.length > 0 && rows.length < totalCount;

  return (
    <section className="mt-10">
      <div className="border-navy-deep flex items-baseline justify-between gap-4 border-b-[3px] pb-2">
        <h2 className={sectionTitle}>{title}</h2>
        {/* react-doctor-disable-next-line react-doctor/rendering-conditional-render -- count is a string, not a number */}
        {count && (
          <p className="text-ink-muted text-body-sm tabular-nums">{count}</p>
        )}
      </div>

      {rows.length === 0 ? (
        <div className={cn(emptyPanel, "mt-4")}>{empty}</div>
      ) : (
        <>
          <ul className="divide-navy-deep border-navy-deep divide-y-2 border-b-2 md:hidden">
            {rows.map((row) => {
              const body = (
                <>
                  <p className="text-ink-muted text-body-sm">
                    {formatEventTime(row.at)}
                  </p>
                  <p className="text-navy-deep mt-1 font-extrabold">
                    {row.title}
                  </p>
                  {row.location && (
                    <p className="text-ink-muted text-body-sm mt-1">
                      {row.location}
                    </p>
                  )}
                  {row.note && (
                    <p className="text-ink-muted text-body-sm mt-1 italic">
                      {row.note}
                    </p>
                  )}
                  <p className="mt-2 flex items-center justify-between gap-3">
                    {row.done ? (
                      <Badge variant="secondary">Checked in</Badge>
                    ) : (
                      <span className="font-poster text-gold-ink text-xl tabular-nums">
                        +{row.points}
                      </span>
                    )}
                    {row.href && !row.done && (
                      <ArrowRight
                        aria-hidden="true"
                        className="text-navy-deep size-5 shrink-0"
                      />
                    )}
                  </p>
                </>
              );
              const rowClass = "block min-h-11 px-1 py-4";

              return (
                <li key={row.key}>
                  {row.href && !row.done ? (
                    <Link
                      href={row.href}
                      className={cn(
                        rowClass,
                        "hover:bg-dino-pale active:bg-dino-pale",
                      )}
                    >
                      {body}
                    </Link>
                  ) : (
                    <div className={rowClass}>{body}</div>
                  )}
                </li>
              );
            })}
          </ul>

          <div className="hidden md:block">
            <Table label={title}>
              <TableCaption className="sr-only">{title}</TableCaption>
              <TableHeader>
                <TableRow className="hover:bg-transparent">
                  <TableHead className="w-44 pr-6 pl-0">When</TableHead>
                  <TableHead className="px-0">Event</TableHead>
                  <TableHead className="px-0 text-right">Points</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {rows.map((row) => (
                  <TableRow key={row.key}>
                    <TableCell className="text-ink-muted text-body-sm py-4 pr-6 pl-0 align-top whitespace-nowrap tabular-nums">
                      {formatEventTime(row.at)}
                    </TableCell>

                    <TableCell className="px-0 py-4 align-top whitespace-normal">
                      <span className="text-navy-deep font-extrabold">
                        {row.title}
                      </span>
                      {row.location && (
                        <span className="text-ink-muted text-body-sm">
                          {" "}
                          · {row.location}
                        </span>
                      )}
                      {row.note && (
                        <span className="text-ink-muted text-body-sm block italic">
                          {row.note}
                        </span>
                      )}
                    </TableCell>

                    <TableCell className="px-0 py-4 text-right align-top">
                      {row.done ? (
                        <Badge variant="secondary">Checked in</Badge>
                      ) : (
                        <span className="font-poster text-gold-ink text-xl tabular-nums">
                          +{row.points}
                        </span>
                      )}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
        </>
      )}

      {truncated && (
        <p className="text-ink-muted text-body-sm mt-4">
          Showing the {rows.length} most recent of {totalCount} events.
        </p>
      )}
    </section>
  );
}
