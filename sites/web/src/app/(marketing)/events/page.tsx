import Link from "next/link";

import { eventArchivePath } from "~/app/portal/_lib/paths";
import { Button, ClosingBand } from "~/components/site";
import { JsonLd } from "~/components/site/json-ld";
import { raised } from "~/components/site/layout";
import { EventsCalendar } from "~/components/site/month-grid";
import { PastEventList } from "~/components/site/past-events";
import {
  getChapterEvents,
  getEventDays,
  getSchoolYearEvents,
} from "~/data/chapter-events";
import { discord, instagram, joinHref } from "~/data/site";
import { isSettled, monthBounds, openingMonth } from "~/lib/event-time";
import { breadcrumbSchema, eventSchema, pageMetadata } from "~/lib/seo";
import { pastSchoolYears } from "~/lib/terms";
import { cn } from "~/lib/utils";

// Hourly: an event published in the portal appears without a deploy.
export const revalidate = 3600;

export const metadata = pageMetadata({
  title: "Events | SASE at Georgia Tech",
  description:
    "General body meetings, recruiter resume workshops, socials, and national conference delegations. Open to all Georgia Tech students unless noted.",
  path: "/events",
});

const pastHeading = (
  <div className="@container">
    <h2 className="font-poster text-[clamp(2.75rem,14cqi,4.75rem)] leading-[0.86] lg:text-[clamp(3rem,23cqi,4.75rem)]">
      Past events
    </h2>
  </div>
);

export default async function EventsPage() {
  const [days, { upcoming, past }] = await Promise.all([
    getEventDays(),
    getChapterEvents(),
  ]);
  const now = new Date();
  // The latest school year with something behind it: this one, or until it has
  // that, the one before.
  const [shownYear, ...earlierYears] = pastSchoolYears(days, now);
  const shown = shownYear
    ? (await getSchoolYearEvents(shownYear))
        .filter((event) => isSettled(event, now))
        .reverse()
    : [];

  return (
    <>
      <JsonLd data={breadcrumbSchema("Events", "/events")} />
      {/* Only upcoming events get a graph — Google drops past-dated Event
          results anyway, and emitting them invites "expired event" warnings. */}
      {upcoming.map((event) => (
        <JsonLd key={event.id} data={eventSchema(event)} />
      ))}
      <EventsCalendar
        month={openingMonth(upcoming, now)}
        events={[...past, ...upcoming]}
        bounds={monthBounds(days, now)}
        now={now}
      />

      {/* The site nav links straight to #past, so the section renders even when
          the live archive is empty rather than dropping the anchor. */}
      <section id="past" className="text-navy-deep px-5 py-16 sm:px-6 lg:py-24">
        <div className="max-w-content mx-auto">
          {shownYear ? (
            <div className="grid gap-x-14 gap-y-5 lg:grid-cols-[20rem_minmax(0,1fr)] lg:items-start">
              <div>
                {pastHeading}
                <div className="mt-5 flex flex-wrap items-baseline gap-x-3">
                  <h3 className="text-2xl font-black tracking-tight">
                    {shownYear}
                  </h3>
                  <p className="text-ink-muted text-body-sm">
                    {shown.length} {shown.length === 1 ? "event" : "events"}
                  </p>
                </div>
                {earlierYears.length > 0 && (
                  <nav aria-label="Earlier school years" className="mt-6">
                    <p className="text-eyebrow tracking-caps font-bold uppercase">
                      Earlier years
                    </p>
                    <ul role="list" className="mt-3 flex flex-wrap gap-3">
                      {earlierYears.map((year) => (
                        <li key={year}>
                          <Link
                            href={eventArchivePath(year)}
                            className={cn(
                              "border-navy-deep text-navy-deep text-body-sm active:bg-dino-pale inline-flex min-h-11 items-center rounded-full border-2 bg-white px-4 py-2 font-bold tabular-nums",
                              raised,
                            )}
                          >
                            {year}
                          </Link>
                        </li>
                      ))}
                    </ul>
                  </nav>
                )}
              </div>
              <PastEventList events={shown} heading="h4" />
            </div>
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
