import Link from "next/link";

import { eventPagePath } from "~/app/portal/_lib/paths";
import { Button, CtaPanel, PageHeader, Section } from "~/components/site";
import { JsonLd } from "~/components/site/json-ld";
import { MonthGrid } from "~/components/site/month-grid";
import { SubscribeLinks } from "~/components/site/subscribe-links";
import { Alert, AlertDescription, AlertTitle } from "~/components/ui/alert";
import { Badge } from "~/components/ui/badge";
import { getChapterEvents, type PublicEvent } from "~/data/chapter-events";
import { discord, instagram, joinHref } from "~/data/site";
import {
  CHAPTER_ZONE,
  localDateKey,
  monthBounds,
  monthGrid,
  monthKeyOf,
  shiftMonth,
} from "~/lib/event-time";
import { breadcrumbSchema, eventSchema, pageMetadata } from "~/lib/seo";

// Hourly: an event published in the portal appears without a deploy.
export const revalidate = 3600;

export const metadata = pageMetadata({
  title: "Events | SASE at Georgia Tech",
  description:
    "General body meetings, recruiter resume workshops, socials, and national conference delegations. Open to all Georgia Tech students unless noted.",
  path: "/events",
});

function ArchiveRow({ event }: { event: PublicEvent }) {
  return (
    <li className="grid gap-x-10 gap-y-3 py-6 sm:grid-cols-[minmax(0,15rem)_1fr] sm:py-8">
      <div className="min-w-0">
        <p className="text-ink-muted text-eyebrow tracking-masthead font-semibold uppercase">
          {event.displayDate}
        </p>
        {event.location && (
          <Badge
            variant="outline"
            className="border-hairline text-ink-muted text-body-sm mt-2 max-w-full rounded-md px-2.5 py-1 text-left leading-snug font-normal whitespace-normal"
          >
            {event.location}
          </Badge>
        )}
      </div>
      <div className="min-w-0">
        <h4 className="font-display text-navy text-h3 font-bold">
          <Link
            href={eventPagePath(event.id)}
            className="decoration-gold/70 hover:decoration-gold hover:text-gold-ink underline decoration-2 underline-offset-4 transition"
          >
            {event.title}
          </Link>
        </h4>
        {event.description && (
          <p className="text-ink-muted text-body mt-2 leading-relaxed break-words">
            {event.description}
          </p>
        )}
      </div>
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

export default async function EventsPage() {
  const { upcoming, past } = await getChapterEvents();
  const events = [...past, ...upcoming];
  const now = new Date();
  const month = monthKeyOf(now);
  const { first, last } = monthBounds(events, now);

  return (
    <>
      <JsonLd data={breadcrumbSchema("Events", "/events")} />
      {/* Only upcoming events get a graph — Google drops past-dated Event
          results anyway, and emitting them invites "expired event" warnings. */}
      {upcoming.map((event) => (
        <JsonLd key={event.id} data={eventSchema(event)} />
      ))}
      <PageHeader
        title="Events."
        body="General body meetings, workshops, socials, and conferences. Open to all Georgia Tech students unless noted."
      />

      <Section size="sm">
        <SubscribeLinks />
        <MonthGrid
          month={month}
          weeks={monthGrid(month, events)}
          previous={month > first ? shiftMonth(month, -1) : null}
          next={month < last ? shiftMonth(month, 1) : null}
          todayKey={localDateKey(now)}
          currentMonth={month}
        />
      </Section>

      {/* The site nav links straight to #past, so the section renders even when
          the live archive is empty rather than dropping the anchor. */}
      <Section id="past" title="What we have run." tone="cream">
        {past.length > 0 ? (
          <div className="space-y-12">
            {groupByYear(past).map((group) => (
              <div key={group.year}>
                <div className="flex flex-wrap items-baseline justify-between gap-4">
                  <h3 className="font-display text-navy text-h3 font-bold">
                    {group.year}
                  </h3>
                  <p className="text-eyebrow tracking-caps text-ink-muted font-semibold uppercase">
                    {group.events.length}{" "}
                    {group.events.length === 1 ? "event" : "events"}
                  </p>
                </div>
                <ul
                  role="list"
                  className="border-hairline divide-hairline mt-5 divide-y border-y"
                >
                  {group.events.map((event) => (
                    <ArchiveRow key={event.id} event={event} />
                  ))}
                </ul>
              </div>
            ))}
          </div>
        ) : (
          <Alert
            role="note"
            className="border-hairline border-t-gold max-w-measure bg-paper gap-y-3 rounded-xl border-t-2 px-6 py-7"
          >
            <AlertTitle className="font-display text-navy text-h3 line-clamp-none font-bold">
              Nothing in the archive yet.
            </AlertTitle>
            <AlertDescription className="text-ink-muted text-body-sm gap-3 leading-relaxed">
              <p>
                Past events show up here after they run. Officers add them from
                the portal, same table as the upcoming calendar.
              </p>
            </AlertDescription>
          </Alert>
        )}
      </Section>

      <Section size="sm">
        <CtaPanel
          title="Room announcements go out weekly."
          body="Dates and rooms shift during the semester. The feed carries every update first, and members get the calendar in their inbox."
        >
          <Button href={joinHref} variant="solid">
            Become a member
          </Button>
          {instagram && (
            <Button href={instagram.href} variant="ghost" external>
              Follow on {instagram.label}
            </Button>
          )}
          {discord && (
            <Button href={discord.href} variant="ghost" external>
              Join the {discord.label}
            </Button>
          )}
        </CtaPanel>
      </Section>
    </>
  );
}
