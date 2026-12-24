import type { Metadata } from "next";
import Link from "next/link";
import { notFound } from "next/navigation";

import {
  eventCardPath,
  eventMonthPath,
  eventPagePath,
  rsvpSignInPath,
} from "~/app/portal/_lib/paths";
import { Button, FactList, PageHeader, TextLink } from "~/components/site";
import { AddToCalendar } from "~/components/site/add-to-calendar";
import { monthName, weekdayName } from "~/components/site/home-sections";
import { JsonLd } from "~/components/site/json-ld";
import { mainSheet, sheet } from "~/components/site/layout";
import { RsvpControl, RsvpProvider } from "~/components/site/rsvp";
import {
  getChapterEvent,
  getChapterEvents,
  type PublicEvent,
} from "~/data/chapter-events";
import { site } from "~/data/site";
import {
  formatClockWithZone,
  formatLongDate,
  isSettled,
  localDateKey,
  monthKeyOf,
  monthLabel,
} from "~/lib/event-time";
import { clipText, eventSchema, pageMetadata } from "~/lib/seo";
import { cn } from "~/lib/utils";

// Hourly, like /events: an event an officer edits shows up without a deploy.
export const revalidate = 3600;

type Params = { params: Promise<{ id: string }> };

/**
 * Upcoming events are built ahead; the archive renders on its first visit and
 * is cached from then on, so a build does not carry two hundred old pages.
 */
export async function generateStaticParams() {
  const { upcoming } = await getChapterEvents();
  return upcoming.map((event) => ({ id: event.id }));
}

/** Absolute, because link-preview crawlers do not resolve a relative path. */
function cardImage(event: PublicEvent) {
  return {
    url: `${site.url}${eventCardPath(event.id, event.modifiedAt)}`,
    width: 1200,
    height: 630,
    alt: `${event.title}, ${event.displayDate}`,
    type: "image/png",
  };
}

function summary(event: PublicEvent) {
  const lead = `${event.displayDate}${event.location ? `, ${event.location}` : ""}.`;
  return clipText(
    event.description ? `${lead} ${event.description}` : lead,
    200,
  );
}

export async function generateMetadata({ params }: Params): Promise<Metadata> {
  const { id } = await params;
  const event = await getChapterEvent(id);
  if (!event) return {};
  return pageMetadata({
    title: `${event.title} | ${site.name}`,
    description: summary(event),
    path: eventPagePath(event.id),
    image: cardImage(event),
  });
}

const crumb =
  "text-body-sm inline-flex min-h-11 items-center rounded-sm underline underline-offset-4 hover:decoration-[3px] active:text-navy";
const mark =
  "border-navy-deep text-eyebrow tracking-caps rounded-full border-2 bg-white px-3 py-1 font-bold uppercase";

export default async function EventPage({ params }: Params) {
  const { id } = await params;
  const event = await getChapterEvent(id);
  if (!event) notFound();

  // The same cut /events uses between "on the calendar" and "what we have run".
  const past = isSettled(event);
  const quiet = past || event.reminder;
  const time = event.reminder ? null : formatClockWithZone(event.startsAt);
  const eventMonth = monthKeyOf(event.startsAt);
  const eventMonthName = monthLabel(eventMonth);
  // The day in the chapter's zone, read back as UTC.
  const day = new Date(localDateKey(event.startsAt));

  const when = (
    <time
      dateTime={
        event.reminder
          ? localDateKey(event.startsAt)
          : event.startsAt.toISOString()
      }
    >
      {formatLongDate(event.startsAt)}
      {time && (
        <>
          <br />
          <span className="font-normal">{time}</span>
        </>
      )}
    </time>
  );

  return (
    <>
      <JsonLd data={eventSchema({ ...event, image: cardImage(event).url })} />

      {/* On a phone the order is title, facts and actions, then the
          description, so the RSVP is never below a long description. */}
      <PageHeader
        title={event.title}
        className={quiet ? "bg-dino-pale" : undefined}
        above={
          <>
            <nav
              aria-label="Breadcrumb"
              className="mb-4 flex flex-wrap gap-x-6"
            >
              <Link href="/events" className={cn(crumb, "font-bold")}>
                <span aria-hidden="true">&larr;&nbsp;</span>All events
              </Link>
              <Link
                href={eventMonthPath(eventMonth)}
                className={cn(crumb, "font-medium")}
              >
                {eventMonthName} calendar
              </Link>
            </nav>
            {quiet && (
              <div className="mb-5 flex flex-wrap gap-2">
                {past && <span className={mark}>Past event</span>}
                {event.reminder && (
                  <span className={mark}>Campus reminder</span>
                )}
              </div>
            )}
          </>
        }
      >
        <div className="grid gap-y-10 lg:grid-cols-[minmax(0,36rem)_minmax(0,1fr)] lg:items-start lg:gap-x-10 xl:grid-cols-[minmax(0,42rem)_minmax(0,1fr)] xl:gap-x-14">
          <div
            className={cn(
              quiet ? sheet : mainSheet,
              "grid sm:grid-cols-[11rem_minmax(0,1fr)] lg:sticky lg:top-28",
            )}
          >
            {/* The date again, very large, for the eye: the list beside it says
                it in full. */}
            <div
              aria-hidden="true"
              className={cn(
                "border-navy-deep flex items-center justify-center gap-4 border-b-2 border-dashed p-5 sm:flex-col sm:gap-3 sm:border-r-2 sm:border-b-0 sm:px-3",
                quiet && "text-ink-muted",
              )}
            >
              <span className="font-poster text-[6rem] leading-[0.8] tabular-nums sm:text-[7rem]">
                {day.getUTCDate()}
              </span>
              <span className="font-mono text-lg leading-tight sm:text-center">
                {weekdayName.format(day)}
                <br />
                {monthName.format(day)}
              </span>
            </div>

            {/* The card's edge and the stub's already rule off the first fact. */}
            <div className="min-w-0 p-5 sm:p-7 [&_dl>:first-child]:border-t-0 [&_dl>:first-child]:pt-0">
              <FactList
                facts={[
                  { term: "When", detail: when },
                  ...(event.location
                    ? [{ term: "Where", detail: event.location }]
                    : []),
                ]}
              />

              <div className="mt-6 flex flex-col items-start">
                {past ? (
                  <>
                    <p className="text-body-sm">This event has passed.</p>
                    <TextLink
                      href="/events"
                      className="text-navy-deep mt-1 font-bold"
                    >
                      See what is coming up
                    </TextLink>
                  </>
                ) : (
                  <RsvpProvider
                    eventIds={event.reminder ? [] : [event.id]}
                    returnTo={event.id}
                  >
                    {event.reminder ? (
                      <p className="text-body-sm leading-relaxed">
                        Campus event, not hosted by SASE GT. No RSVP or check-in
                        needed.
                      </p>
                    ) : (
                      <RsvpControl
                        eventId={event.id}
                        title={event.title}
                        startsAt={event.startsAt.toISOString()}
                        prominent
                      >
                        <Button
                          href={rsvpSignInPath(event.id)}
                          variant="primary"
                          className="w-full justify-center sm:w-auto"
                        >
                          Sign in to RSVP
                        </Button>
                      </RsvpControl>
                    )}
                    <div className="mt-6 w-full">
                      <p className="text-eyebrow tracking-caps mb-1 font-bold uppercase">
                        Add to your calendar
                      </p>
                      <div className="flex flex-col items-start">
                        <AddToCalendar event={event} />
                      </div>
                    </div>
                  </RsvpProvider>
                )}
              </div>
            </div>
          </div>

          {(Boolean(event.description) || !past) && (
            <div className="max-w-measure min-w-0 lg:pt-32">
              <h2 className="sr-only">About this event</h2>
              {event.description ? (
                <p className="text-lead leading-relaxed break-words whitespace-pre-line">
                  {event.description}
                </p>
              ) : (
                <p className="text-lead leading-relaxed">
                  Open to all Georgia Tech students unless noted. Day-of room
                  updates go out on Discord and Instagram.
                </p>
              )}
            </div>
          )}
        </div>
      </PageHeader>
    </>
  );
}
