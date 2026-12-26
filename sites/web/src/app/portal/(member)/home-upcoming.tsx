"use client";

import { EventService } from "@buzz/contract/gen/buzz/v1/event_pb";
import { useQuery } from "@connectrpc/connect-query";
import { ArrowRight } from "lucide-react";
import Link from "next/link";

import { SoftButton } from "~/app/portal/_components/controls";
import { QueryError } from "~/app/portal/_components/query-error";
import { ruledList } from "~/app/portal/_components/styles";
import { formatEventTime } from "~/app/portal/_lib/format";
import { AddToCalendar } from "~/components/site/add-to-calendar";
import { Skeleton } from "~/components/ui/skeleton";
import { isReminder } from "~/lib/event-time";
import { cn } from "~/lib/utils";
import { upcomingEvents, type UpcomingEvent } from "~/rpc/events";
import { useRsvp } from "./events/use-rsvp";

/** How many rows the home shows before "All events". */
const SHOWN = 5;

const rowButton = "h-auto min-h-11 shrink-0 px-4";
const outlined = "border-navy text-navy";
const pale = "bg-dino-pale text-navy hover:bg-dino-pale hover:text-navy";
const still = "text-navy shrink-0 text-[0.9375rem] font-extrabold";

function UpcomingRow({ event }: { event: UpcomingEvent }) {
  const { rsvp, cancel, busy } = useRsvp();
  const going = !!event.rsvpedAt;
  const waitlisted = event.waitlistPosition !== null;

  let action: React.ReactNode = null;
  if (event.attendedAt) {
    action = <p className={still}>Checked in</p>;
  } else if (!event.rsvpOpen) {
    action = going ? <p className={still}>Going</p> : null;
  } else if (going || waitlisted) {
    action = (
      <SoftButton
        type="button"
        variant={waitlisted ? "outline" : "ghost"}
        disabled={busy}
        aria-label={
          cancel.isPending
            ? undefined
            : waitlisted
              ? `Leave waitlist for ${event.title}`
              : `Going to ${event.title}. Cancel RSVP`
        }
        onClick={() => cancel.mutate({ eventId: event.id })}
        className={cn(rowButton, waitlisted ? outlined : pale)}
      >
        {cancel.isPending
          ? "Cancelling..."
          : waitlisted
            ? "Leave waitlist"
            : "Going"}
      </SoftButton>
    );
  } else {
    action = (
      <SoftButton
        type="button"
        variant="outline"
        disabled={busy}
        aria-label={
          rsvp.isPending
            ? undefined
            : event.full
              ? `Join waitlist for ${event.title}`
              : `RSVP to ${event.title}`
        }
        onClick={() => rsvp.mutate({ eventId: event.id })}
        className={cn(rowButton, outlined)}
      >
        {rsvp.isPending ? "Saving..." : event.full ? "Join waitlist" : "RSVP"}
      </SoftButton>
    );
  }

  return (
    <li className="flex min-h-[5.75rem] flex-wrap items-center gap-x-3 py-2.5">
      <div className="min-w-0 flex-1">
        <h3 className="text-navy-deep leading-tight font-extrabold break-words">
          {event.title}
        </h3>
        <p className="text-ink-muted mt-0.5 text-[0.9375rem]">
          {formatEventTime(event.startsAt)}
        </p>
        {event.location && (
          <p className="text-ink-muted text-[0.9375rem]">{event.location}</p>
        )}
        {waitlisted ? (
          <p className="text-ink-muted text-[0.8125rem] font-bold">
            Waitlist #{event.waitlistPosition}
          </p>
        ) : (
          event.full &&
          !going && (
            <p className="text-ink-muted text-[0.8125rem] font-bold">Full</p>
          )
        )}
      </div>
      {action}
      {/* What the toast points at when no invite was sent. */}
      {going && rsvp.data && !rsvp.data.invited && (
        <div className="flex basis-full flex-wrap gap-x-4">
          <AddToCalendar event={{ ...event, reminder: isReminder(event) }} />
        </div>
      )}
    </li>
  );
}

/** The home's next events, each with its RSVP. Open ones sit above the tabs. */
export function HomeUpcoming() {
  const upcoming = useQuery(
    EventService.method.upcoming,
    {},
    { select: upcomingEvents },
  );

  if (upcoming.isPending) {
    return (
      <div aria-busy="true" aria-live="polite" className="grid gap-3 py-3">
        <span className="sr-only">Loading upcoming events.</span>
        <Skeleton className="h-16 w-full rounded" />
        <Skeleton className="h-16 w-full rounded" />
      </div>
    );
  }
  if (upcoming.error) return <QueryError query={upcoming} className="py-4" />;

  const rows = upcoming.data
    .filter((event) => !event.checkInOpen)
    .slice(0, SHOWN);

  return (
    <>
      {upcoming.data.length === 0 && (
        <p className="text-ink-muted py-4">No upcoming events.</p>
      )}
      {rows.length > 0 && (
        <ul
          aria-label="Upcoming events"
          className={cn(ruledList, "border-t-0")}
        >
          {rows.map((event) => (
            <UpcomingRow key={event.id} event={event} />
          ))}
        </ul>
      )}
      <Link
        href="/portal/events"
        className="text-navy mt-2 inline-flex min-h-11 items-center gap-2 font-extrabold"
      >
        All events
        <ArrowRight aria-hidden="true" className="size-5" />
      </Link>
    </>
  );
}
