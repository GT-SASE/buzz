"use client";

import { EventService } from "@buzz/contract/gen/buzz/v1/event_pb";
import { useMutation, useQuery } from "@connectrpc/connect-query";
import Link from "next/link";
import { useEffect, useRef } from "react";
import { toast } from "sonner";

import { PageTitle } from "~/app/portal/_components/page-title";
import { QueryError } from "~/app/portal/_components/query-error";
import { checkInAction, emptyPanel } from "~/app/portal/_components/styles";
import { formatEventTime } from "~/app/portal/_lib/format";
import { eventRowId } from "~/app/portal/_lib/paths";
import { Badge } from "~/components/ui/badge";
import { SoftButton } from "~/app/portal/_components/controls";
import { AddToCalendar } from "~/components/site/add-to-calendar";
import { Button } from "~/components/ui/button";
import { Skeleton } from "~/components/ui/skeleton";
import { errorText } from "~/rpc/errors";
import { isReminder } from "~/lib/event-time";
import { useInvalidate } from "~/rpc/invalidate";
import { cn } from "~/lib/utils";
import { upcomingEvents, type UpcomingEvent } from "~/rpc/events";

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

  const invalidate = useInvalidate();
  const refresh = () =>
    invalidate(EventService.method.upcoming, EventService.method.home);
  const rsvp = useMutation(EventService.method.rsvp, {
    onSuccess: async (result) => {
      if (result.waitlisted) {
        toast.success(
          `You're on the waitlist, number ${result.waitlistPosition}. We'll email you if a seat opens.`,
        );
      } else {
        toast.success(
          result.invited
            ? "You're in. Calendar invite sent."
            : "You're in. Add it to your calendar below.",
        );
      }
      await refresh();
    },
    onError: (error) => toast.error(errorText(error)),
  });
  const cancel = useMutation(EventService.method.cancelRsvp, {
    onSuccess: async (result) => {
      toast.success(
        result.uninvited
          ? "RSVP cancelled and taken off your calendar."
          : "RSVP cancelled.",
      );
      await refresh();
    },
    onError: (error) => toast.error(errorText(error)),
  });
  const busy = rsvp.isPending || cancel.isPending;

  return (
    <li
      ref={rowRef}
      id={eventRowId(event.id)}
      data-focused={focused || undefined}
      className="data-[focused]:bg-dino-pale data-[focused]:outline-navy-deep scroll-mt-20 py-5 data-[focused]:px-3 data-[focused]:outline-2 sm:py-6"
    >
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0">
          <p className="text-gold-ink text-body-sm font-bold">
            {formatEventTime(event.startsAt)}
          </p>
          <h2 className="text-navy-deep sm:text-h3 mt-1 text-xl font-extrabold break-words">
            {event.title}
          </h2>
          {event.location && (
            <p className="text-ink-muted text-body-sm mt-1">{event.location}</p>
          )}
        </div>
        {event.attendedAt ? (
          <Badge variant="secondary">Checked in</Badge>
        ) : event.checkInOpen ? (
          <Badge className="bg-gold-bright text-navy-deep border-transparent">
            Check-in open
          </Badge>
        ) : event.rsvpedAt ? (
          <Badge className="bg-gold-bright text-navy-deep border-transparent">
            Going
          </Badge>
        ) : event.waitlistPosition !== null ? (
          <Badge variant="secondary">Waitlist #{event.waitlistPosition}</Badge>
        ) : event.full ? (
          <Badge variant="secondary">Full</Badge>
        ) : null}
      </div>

      {event.description && (
        <p className="text-ink-muted text-body-sm mt-3">{event.description}</p>
      )}

      {event.rsvpOpen && event.seatsLeft !== null && !event.rsvpedAt && (
        <p className="text-ink-muted text-body-sm mt-3 tabular-nums">
          {event.full
            ? event.waitlistPosition !== null
              ? "This event is full. You are on the waitlist."
              : "This event is full. Join the waitlist and we will email you if a seat opens."
            : `${event.seatsLeft} ${event.seatsLeft === 1 ? "seat" : "seats"} left.`}
        </p>
      )}

      <div className="mt-5 flex flex-wrap items-center gap-3 empty:hidden">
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
        {!event.rsvpOpen && !event.checkInOpen && !event.attendedAt && (
          <p className="text-ink-muted text-body-sm">
            Started. Check-in is closed.
          </p>
        )}
        {event.rsvpOpen &&
          (event.rsvpedAt || event.waitlistPosition !== null ? (
            <SoftButton
              type="button"
              variant="outline"
              disabled={busy}
              onClick={() => cancel.mutate({ eventId: event.id })}
              className="min-h-11 w-full sm:w-auto"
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
        {event.rsvpedAt && (
          <AddToCalendar event={{ ...event, reminder: isReminder(event) }} />
        )}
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
    <div className="mx-auto w-full max-w-2xl px-5 pt-5 pb-10 sm:px-6 sm:pt-10 sm:pb-14">
      <PageTitle
        title="Upcoming events."
        body="RSVP and the event goes on your calendar. Cancel and it comes off. You still check in at the door for points."
      />

      {upcoming.isPending ? (
        <div aria-busy="true" aria-live="polite" className="mt-6 grid gap-4">
          <span className="sr-only">Loading upcoming events.</span>
          <Skeleton className="h-36 w-full rounded-[1.125rem]" />
          <Skeleton className="h-36 w-full rounded-[1.125rem]" />
        </div>
      ) : upcoming.error ? (
        <QueryError query={upcoming} className="mt-6" />
      ) : upcoming.data.length === 0 ? (
        <div className={cn(emptyPanel, "mt-6")}>
          <h2 className="text-navy-deep text-h3 font-extrabold">
            Nothing on the calendar yet.
          </h2>
          <p className="text-ink-muted text-body-sm max-w-measure mx-auto mt-2">
            When an officer posts an event, it shows up here so you can RSVP.
            Check-in still happens at the door.
          </p>
          <Link
            href="/portal/check-in"
            className="text-navy-deep mt-5 inline-flex min-h-11 items-center font-bold underline underline-offset-4"
          >
            Go to check-in
          </Link>
        </div>
      ) : (
        <ul className="divide-navy-deep border-navy-deep divide-y-2 border-b-2">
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
  );
}
