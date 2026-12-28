"use client";

import { EventService } from "@buzz/contract/gen/buzz/v1/event_pb";
import { useQuery } from "@connectrpc/connect-query";
import Link from "next/link";
import { useEffect, useRef } from "react";

import { PageTitle } from "~/app/portal/_components/page-title";
import { QueryError } from "~/app/portal/_components/query-error";
import { isRefused } from "~/rpc/errors";
import {
  checkInAction,
  emptyPanel,
  livePill,
  openSquare,
  page,
  ruledList,
  sectionTitle,
} from "~/app/portal/_components/styles";
import { formatDay, formatEventTime } from "~/app/portal/_lib/format";
import { eventRowId } from "~/app/portal/_lib/paths";
import { Badge } from "~/components/ui/badge";
import { SoftButton } from "~/app/portal/_components/controls";
import { AddToCalendar } from "~/components/site/add-to-calendar";
import { Button } from "~/components/ui/button";
import { Skeleton } from "~/components/ui/skeleton";
import { cn } from "~/lib/utils";
import { upcomingEvents, type UpcomingEvent } from "~/rpc/events";
import { useRsvp } from "./use-rsvp";

type Upcoming = UpcomingEvent;

function EventRow({
  event,
  focused,
}: {
  event: Upcoming;
  /** The row a public "Sign in to RSVP" link asked for. */
  focused: boolean;
}) {
  const rowRef = useRef<HTMLLIElement>(null);
  useEffect(() => {
    if (focused) rowRef.current?.scrollIntoView({ block: "center" });
  }, [focused]);

  const { rsvp, cancel, busy } = useRsvp();
  const held = !!event.rsvpedAt || event.waitlistPosition !== null;
  // The door opens two hours early, so someone can be in before the start. A
  // listing takes no new RSVP, but one made before can still be cancelled.
  const canRsvp =
    !event.attendedAt && (event.rsvpOpen || (event.reminder && held));

  return (
    <li
      ref={rowRef}
      id={eventRowId(event.id)}
      data-focused={focused || undefined}
      className="data-[focused]:bg-dino-pale data-[focused]:outline-navy-deep scroll-mt-20 py-4 data-[focused]:px-3 data-[focused]:outline-2"
    >
      <div className="flex flex-wrap items-start justify-between gap-x-6 gap-y-2">
        <div className="min-w-0">
          <p className="text-navy-deep text-sm font-extrabold">
            {event.reminder
              ? formatDay(event.startsAt)
              : formatEventTime(event.startsAt)}
          </p>
          <h2 className="text-navy-deep mt-0.5 text-xl font-extrabold break-words">
            {event.title}
          </h2>
          {event.location && (
            <p className="text-ink-muted text-sm break-words">
              {event.location}
            </p>
          )}
        </div>
        {event.attendedAt ? (
          <Badge variant="secondary">Checked in</Badge>
        ) : event.checkInOpen ? (
          <p className="text-navy-deep flex items-center gap-2 text-sm font-extrabold">
            <span aria-hidden="true" className={openSquare} />
            Check-in open
          </p>
        ) : event.rsvpedAt ? (
          <Badge className={livePill}>Going</Badge>
        ) : event.waitlistPosition !== null ? (
          <Badge variant="secondary">Waitlist #{event.waitlistPosition}</Badge>
        ) : event.full ? (
          <Badge variant="secondary">Full</Badge>
        ) : null}
      </div>

      {event.description && (
        <p className="text-ink-muted text-body-sm mt-2 break-words whitespace-pre-line">
          {event.description}
        </p>
      )}

      {canRsvp && event.seatsLeft !== null && !event.rsvpedAt && (
        <p className="text-ink-muted mt-2 text-sm tabular-nums">
          {event.full
            ? event.waitlistPosition !== null
              ? "Full. You are on the waitlist."
              : "Full. Open seats go to the waitlist in order."
            : `${event.seatsLeft} ${event.seatsLeft === 1 ? "seat" : "seats"} left.`}
        </p>
      )}

      <div className="mt-3 flex flex-wrap items-center gap-3 empty:hidden">
        {event.checkInOpen && !event.attendedAt && (
          <Button
            asChild
            className={cn(
              checkInAction,
              "mr-1 mb-1 min-h-12 py-3 text-base sm:w-auto sm:px-10",
            )}
          >
            <Link href="/portal/check-in">Check in</Link>
          </Button>
        )}
        {!event.reminder &&
          !event.rsvpOpen &&
          !event.checkInOpen &&
          !event.attendedAt && (
            <p className="text-ink-muted text-body-sm">Check-in is closed.</p>
          )}
        {canRsvp &&
          (held ? (
            <SoftButton
              type="button"
              variant="outline"
              disabled={busy}
              onClick={() => cancel.mutate({ eventId: event.id })}
              className="border-navy text-navy min-h-11 w-full sm:w-auto"
            >
              {cancel.isPending
                ? "Cancelling..."
                : event.waitlistPosition !== null
                  ? "Leave waitlist"
                  : "Cancel RSVP"}
            </SoftButton>
          ) : (
            <SoftButton
              type="button"
              disabled={busy}
              onClick={() => rsvp.mutate({ eventId: event.id })}
              className="min-h-11 w-full sm:w-auto"
            >
              {rsvp.isPending
                ? "Saving..."
                : event.full
                  ? "Join waitlist"
                  : "RSVP"}
            </SoftButton>
          ))}
        {event.rsvpedAt && <AddToCalendar event={event} />}
      </div>
    </li>
  );
}

export function UpcomingEvents({ focusId }: { focusId?: string }) {
  const upcoming = useQuery(
    EventService.method.upcoming,
    {},
    { select: upcomingEvents },
  );

  return (
    <div className={page}>
      <PageTitle title="Upcoming events" />

      <div className="mt-6 max-w-3xl">
        {upcoming.isPending ? (
          <div aria-busy="true" aria-live="polite">
            <span className="sr-only">Loading upcoming events.</span>
            <div aria-hidden="true" className={ruledList}>
              {[0, 1, 2].map((row) => (
                <div key={row} className="grid gap-2 py-4">
                  <Skeleton className="h-4 w-32 rounded" />
                  <Skeleton className="h-5 w-56 max-w-full rounded" />
                  <Skeleton className="h-11 w-28 rounded" />
                </div>
              ))}
            </div>
          </div>
        ) : upcoming.data === undefined || isRefused(upcoming.error) ? (
          <QueryError query={upcoming} />
        ) : upcoming.data.length === 0 ? (
          <div className={emptyPanel}>
            <h2 className={sectionTitle}>No upcoming events</h2>
            <Link
              href="/portal/check-in"
              className="text-navy-deep mt-4 inline-flex min-h-11 items-center font-bold underline underline-offset-4"
            >
              Go to check-in
            </Link>
          </div>
        ) : (
          <ul className={ruledList}>
            {upcoming.data.map((event) => (
              <EventRow
                key={event.id}
                event={event}
                focused={event.id === focusId}
              />
            ))}
          </ul>
        )}
      </div>
    </div>
  );
}
