import Link from "next/link";

import { eventPagePath } from "~/app/portal/_lib/paths";
import { Button, ClosingBand } from "~/components/site";
import { JsonLd } from "~/components/site/json-ld";
import { EventsCalendar } from "~/components/site/month-grid";
import { getChapterEvents, type PublicEvent } from "~/data/chapter-events";
import { joinHref } from "~/data/site";
import { getLinks } from "~/data/site-content";
import { CHAPTER_ZONE, localDateKey, monthKeyOf } from "~/lib/event-time";
import { breadcrumbSchema, eventSchema, pageMetadata } from "~/lib/seo";
import { cn } from "~/lib/utils";

// Hourly: an event published in the portal appears without a deploy.
export const revalidate = 3600;

export const metadata = pageMetadata({
  title: "Events | SASE at Georgia Tech",
  description:
    "General body meetings, recruiter resume workshops, socials, and national conference delegations. Open to all Georgia Tech students unless noted.",
  path: "/events",
});

const shortDate = new Intl.DateTimeFormat("en-US", {
  month: "short",
  day: "numeric",
  timeZone: CHAPTER_ZONE,
});

/** One ruled line of the archive. The title's link covers the whole row. */
function ArchiveRow({ event }: { event: PublicEvent }) {
  return (
    <li className="border-navy-deep hover:bg-dino-pale active:bg-dino-pale relative grid grid-cols-[3.875rem_minmax(0,1fr)] content-start items-baseline gap-x-2.5 gap-y-1 border-t-2 py-4 sm:grid-cols-[5rem_minmax(0,1fr)_minmax(0,14rem)] sm:gap-x-5 sm:px-1.5 sm:py-5">
      <time
        dateTime={localDateKey(event.startsAt)}
        className="text-navy text-body-sm font-bold"
      >
        {shortDate.format(event.startsAt)}
      </time>
      <h4 className="text-[clamp(1.125rem,2vw,1.5rem)] leading-tight font-black tracking-tight break-words">
        <Link
          href={eventPagePath(event.id)}
          className="decoration-gold-bright underline-offset-4 after:absolute after:inset-0 hover:underline hover:decoration-[3px]"
        >
          {event.title}
        </Link>
      </h4>
      {event.location && (
        <p className="text-ink-muted text-body-sm col-start-2 break-words sm:col-start-3 sm:row-start-1 sm:text-right">
          {event.location}
        </p>
      )}
      {event.description && (
        <p className="text-ink-muted text-body-sm col-start-2 line-clamp-2 break-words">
          {event.description}
        </p>
      )}
    </li>
  );
}

const yearOf = new Intl.DateTimeFormat("en-US", {
  year: "numeric",
  timeZone: CHAPTER_ZONE,
});

/** Past rows arrive newest-first, so years come out newest-first too. */
function groupByYear(events: PublicEvent[]) {
  const groups: { year: string; events: PublicEvent[] }[] = [];
  for (const event of events) {
    const year = yearOf.format(event.startsAt);
    const last = groups[groups.length - 1];
    if (last?.year === year) last.events.push(event);
    else groups.push({ year, events: [event] });
  }
  return groups;
}

const pastHeading = (
  <div className="@container">
    <h2 className="font-poster text-[clamp(2.75rem,14cqi,4.75rem)] leading-[0.86] lg:text-[clamp(3rem,23cqi,4.75rem)]">
      Past events
    </h2>
  </div>
);

export default async function EventsPage() {
  const [{ upcoming, past }, { instagram, discord }] = await Promise.all([
    getChapterEvents(),
    getLinks(),
  ]);
  const now = new Date();

  return (
    <>
      <JsonLd data={breadcrumbSchema("Events", "/events")} />
      {/* Only upcoming events get a graph — Google drops past-dated Event
          results anyway, and emitting them invites "expired event" warnings. */}
      {upcoming.map((event) => (
        <JsonLd key={event.id} data={eventSchema(event)} />
      ))}
      <EventsCalendar
        month={monthKeyOf(now)}
        events={[...past, ...upcoming]}
        now={now}
      />

      {/* The site nav links straight to #past, so the section renders even when
          the live archive is empty rather than dropping the anchor. */}
      <section id="past" className="text-navy-deep px-5 py-16 sm:px-6 lg:py-24">
        <div className="max-w-content mx-auto">
          {past.length > 0 ? (
            groupByYear(past).map((group, i) => (
              <div
                key={group.year}
                className={cn(
                  "grid gap-x-14 gap-y-5 lg:grid-cols-[20rem_minmax(0,1fr)] lg:items-start",
                  i > 0 && "mt-12",
                )}
              >
                <div>
                  {i === 0 && pastHeading}
                  <div
                    className={cn(
                      "flex flex-wrap items-baseline gap-x-3",
                      i === 0 && "mt-5",
                    )}
                  >
                    <h3 className="text-2xl font-black tracking-tight">
                      {group.year}
                    </h3>
                    <p className="text-ink-muted text-body-sm">
                      {group.events.length}{" "}
                      {group.events.length === 1 ? "event" : "events"}
                    </p>
                  </div>
                </div>
                <ul role="list" className="border-navy-deep border-b-2">
                  {group.events.map((event) => (
                    <ArchiveRow key={event.id} event={event} />
                  ))}
                </ul>
              </div>
            ))
          ) : (
            <>
              {pastHeading}
              <div
                role="note"
                className="border-navy-deep max-w-measure mt-8 rounded-[1.125rem] border-2 p-6 sm:p-8"
              >
                <p className="text-h3 font-black tracking-tight">
                  No past events yet.
                </p>
                <p className="text-body-sm mt-2">
                  Events are listed here after they happen.
                </p>
              </div>
            </>
          )}
        </div>
      </section>

      <ClosingBand
        title="Dates and rooms can change."
        body="Updates go out on Instagram and Discord first."
      >
        <Button href={joinHref}>Become a member</Button>
        {instagram && (
          <Button
            href={instagram.href}
            variant="frame"
            external
            className="bg-white"
          >
            Follow on {instagram.label}
          </Button>
        )}
        {discord && (
          <Button
            href={discord.href}
            variant="frame"
            external
            className="bg-white"
          >
            Join the {discord.label}
          </Button>
        )}
      </ClosingBand>
    </>
  );
}
