import { ChevronDown } from "lucide-react";
import Link from "next/link";

import {
  eventMonthPath,
  eventPagePath,
  rsvpSignInPath,
} from "~/app/portal/_lib/paths";
import {
  Button,
  CtaPanel,
  EventCard,
  PageHeader,
  SaseDino,
  Section,
  TextLink,
} from "~/components/site";
import { AddToCalendar } from "~/components/site/add-to-calendar";
import { EventsToolbar } from "~/components/site/events-toolbar";
import { JsonLd } from "~/components/site/json-ld";
import { RsvpControl, RsvpProvider } from "~/components/site/rsvp";
import { Alert, AlertDescription, AlertTitle } from "~/components/ui/alert";
import { Badge } from "~/components/ui/badge";
import { getChapterEvents, type PublicEvent } from "~/data/chapter-events";
import { discord, instagram, joinHref } from "~/data/site";
import { CHAPTER_ZONE, monthKeyOf } from "~/lib/event-time";
import { breadcrumbSchema, eventSchema, pageMetadata } from "~/lib/seo";

// Hourly: an event published in the portal appears without a deploy.
export const revalidate = 3600;

export const metadata = pageMetadata({
  title: "Events | SASE at Georgia Tech",
  description:
    "General body meetings, recruiter resume workshops, socials, and national conference delegations. Open to all Georgia Tech students unless noted.",
  path: "/events",
});

function EmptyState({
  title,
  tone = "cream",
  children,
}: {
  title: string;
  tone?: "cream" | "paper";
  children: React.ReactNode;
}) {
  return (
    <Alert
      role="note"
      className={`border-hairline border-t-gold max-w-measure gap-y-3 rounded-xl border-t-2 px-6 py-7 ${
        tone === "paper" ? "bg-paper" : "bg-cream"
      }`}
    >
      <AlertTitle className="font-display text-navy text-h3 line-clamp-none font-bold">
        {title}
      </AlertTitle>
      <AlertDescription className="text-ink-muted text-body-sm gap-3 leading-relaxed">
        {children}
      </AlertDescription>
    </Alert>
  );
}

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

      <Section title="On the calendar now.">
        <EventsToolbar
          view="list"
          monthHref={eventMonthPath(monthKeyOf(new Date()))}
        />
        {upcoming.length > 0 ? (
          <RsvpProvider
            eventIds={upcoming
              .filter((event) => !event.reminder)
              .map((event) => event.id)}
          >
            <div className="grid gap-x-8 gap-y-10 sm:grid-cols-2 lg:grid-cols-3">
              {upcoming.map((event) => (
                <EventCard key={event.id} event={event}>
                  {!event.reminder && (
                    <RsvpControl
                      eventId={event.id}
                      title={event.title}
                      startsAt={event.startsAt.toISOString()}
                    >
                      <TextLink href={rsvpSignInPath(event.id)}>
                        Sign in to RSVP
                        <span className="sr-only"> for {event.title}</span>
                      </TextLink>
                    </RsvpControl>
                  )}
                  <TextLink href={eventPagePath(event.id)}>
                    Event details
                    <span className="sr-only"> for {event.title}</span>
                  </TextLink>
                  <details className="group/cal w-full">
                    <summary className="text-ink-muted hover:text-navy text-body-sm inline-flex min-h-11 cursor-pointer list-none items-center gap-1.5 py-2 font-medium transition [&::-webkit-details-marker]:hidden">
                      <span>Add to calendar</span>
                      <span className="sr-only"> for {event.title}</span>
                      <ChevronDown
                        aria-hidden="true"
                        className="size-4 shrink-0 transition-transform duration-200 group-open/cal:rotate-180"
                      />
                    </summary>
                    <div className="flex flex-col items-start pb-1">
                      <AddToCalendar event={event} />
                    </div>
                  </details>
                </EventCard>
              ))}
            </div>
          </RsvpProvider>
        ) : (
          <div className="flex flex-col items-start gap-6 sm:flex-row sm:items-end sm:gap-10">
            <SaseDino className="h-28 sm:h-36" />
            <EmptyState title="Nothing scheduled yet.">
              <p>
                Dates go up here as soon as the board has rooms confirmed.
                Announcements go out on the feeds first.
              </p>
              <div className="flex flex-wrap items-center gap-x-6 gap-y-1">
                {instagram && (
                  <TextLink href={instagram.href} external>
                    Follow on {instagram.label}
                  </TextLink>
                )}
                {discord && (
                  <TextLink href={discord.href} external>
                    Join the {discord.label}
                  </TextLink>
                )}
              </div>
            </EmptyState>
          </div>
        )}

        <div className="border-hairline mt-10 flex flex-wrap items-center justify-between gap-x-6 gap-y-2 border-t pt-4">
          <TextLink href="/events#past">
            {past.length > 0
              ? `See the archive (${past.length} past ${past.length === 1 ? "event" : "events"})`
              : "See the archive"}
          </TextLink>
        </div>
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
          <EmptyState title="Nothing in the archive yet." tone="paper">
            <p>
              Past events show up here after they run. Officers add them from
              the portal, same table as the upcoming calendar.
            </p>
          </EmptyState>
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
