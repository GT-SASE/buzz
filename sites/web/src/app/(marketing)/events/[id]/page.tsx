import type { Metadata } from "next";
import Link from "next/link";
import { notFound } from "next/navigation";

import {
  eventCardPath,
  eventMonthPath,
  eventPagePath,
  rsvpSignInPath,
} from "~/app/portal/_lib/paths";
import { Button, Card, Eyebrow, TextLink } from "~/components/site";
import { AddToCalendar } from "~/components/site/add-to-calendar";
import { JsonLd } from "~/components/site/json-ld";
import { RsvpControl, RsvpProvider } from "~/components/site/rsvp";
import { Badge } from "~/components/ui/badge";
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

export default async function EventPage({ params }: Params) {
  const { id } = await params;
  const event = await getChapterEvent(id);
  if (!event) notFound();

  // The same cut /events uses between "on the calendar" and "what we have run".
  const past = isSettled(event);
  const time = event.reminder ? null : formatClockWithZone(event.startsAt);
  const eventMonth = monthKeyOf(event.startsAt);
  const eventMonthName = monthLabel(eventMonth);

  return (
    <>
      <JsonLd data={eventSchema({ ...event, image: cardImage(event).url })} />

      {/* The header's own geometry (PageHeader's rule, padding and two columns),
          with the back link above it and the facts and actions beside the title.
          On a phone the order is title, facts and actions, then the description,
          so the RSVP is never below a long description. */}
      <div className="relative overflow-hidden px-5 pt-6 pb-12 sm:px-6 sm:pt-10 sm:pb-20">
        <div className="max-w-content relative mx-auto">
          <nav aria-label="Breadcrumb" className="mb-4 flex flex-wrap gap-x-6">
            <Link
              href="/events"
              className="text-navy decoration-gold hover:text-gold-ink text-body-sm inline-flex min-h-11 items-center font-semibold underline decoration-2 underline-offset-4 transition"
            >
              <span aria-hidden="true">&larr;&nbsp;</span>All events
            </Link>
            <Link
              href={eventMonthPath(eventMonth)}
              className="text-ink-muted hover:text-navy text-body-sm inline-flex min-h-11 items-center font-medium underline underline-offset-4 transition"
            >
              {eventMonthName} calendar
            </Link>
          </nav>

          <div className="rule-heavy grid gap-x-16 gap-y-8 pt-8 lg:grid-cols-[1.35fr_1fr] lg:grid-rows-[auto_1fr] lg:items-start">
            <div className="lg:col-start-1 lg:row-start-1">
              {(past || event.reminder) && (
                <div className="mb-5 flex flex-wrap items-center gap-2">
                  {past && (
                    <Badge
                      variant="secondary"
                      className="text-eyebrow tracking-masthead rounded-md px-2.5 py-1 font-semibold uppercase"
                    >
                      Past event
                    </Badge>
                  )}
                  {event.reminder && (
                    <Badge
                      variant="outline"
                      className="border-hairline text-ink-muted text-eyebrow tracking-masthead rounded-md px-2.5 py-1 font-semibold uppercase"
                    >
                      Campus reminder
                    </Badge>
                  )}
                </div>
              )}
              <h1 className="font-display text-navy text-h1 font-bold tracking-tight text-balance">
                {event.title}
              </h1>
            </div>

            <Card
              tone="cream"
              className="border-hairline border-t-gold rounded-xl border border-t-2 lg:col-start-2 lg:row-span-2 lg:row-start-1"
            >
              <dl className="grid gap-x-6 gap-y-4 sm:grid-cols-[5rem_1fr]">
                <Eyebrow as="dt" tone="gold" rule={false} className="sm:pt-1">
                  When
                </Eyebrow>
                <dd className="text-body text-ink font-medium">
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
                        <span className="text-ink-muted font-normal">
                          {time}
                        </span>
                      </>
                    )}
                  </time>
                </dd>
                {event.location && (
                  <>
                    <Eyebrow
                      as="dt"
                      tone="gold"
                      rule={false}
                      className="sm:pt-1"
                    >
                      Where
                    </Eyebrow>
                    <dd className="text-body text-ink">{event.location}</dd>
                  </>
                )}
              </dl>

              <div className="border-hairline mt-6 flex flex-col items-start border-t pt-5">
                {past ? (
                  <>
                    <p className="text-ink-muted text-body-sm">
                      This event has passed.
                    </p>
                    <TextLink href="/events" className="mt-1">
                      See what is coming up
                    </TextLink>
                  </>
                ) : (
                  <RsvpProvider
                    eventIds={event.reminder ? [] : [event.id]}
                    returnTo={event.id}
                  >
                    {event.reminder ? (
                      <p className="text-ink-muted text-body-sm leading-relaxed">
                        Campus listing &mdash; not hosted by SASE GT. No RSVP or
                        check-in needed.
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
                    <div className="border-hairline mt-5 w-full border-t pt-4">
                      <p className="text-eyebrow tracking-masthead text-ink-muted mb-1 font-semibold uppercase">
                        Add to your calendar
                      </p>
                      <div className="flex flex-col items-start">
                        <AddToCalendar event={event} />
                      </div>
                    </div>
                  </RsvpProvider>
                )}
              </div>
            </Card>

            {(Boolean(event.description) || !past) && (
              <div className="max-w-measure lg:col-start-1 lg:row-start-2">
                <h2 className="sr-only">About this event</h2>
                {event.description ? (
                  <p className="text-body text-ink leading-relaxed break-words whitespace-pre-line">
                    {event.description}
                  </p>
                ) : (
                  <p className="text-body text-ink-muted leading-relaxed">
                    Open to all Georgia Tech students unless noted. Day-of room
                    updates go out on Discord and Instagram.
                  </p>
                )}
              </div>
            )}
          </div>
        </div>
      </div>
    </>
  );
}
