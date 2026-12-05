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
import { EventsToolbar } from "~/components/site/events-toolbar";
import { JsonLd } from "~/components/site/json-ld";
import { RsvpControl, RsvpProvider } from "~/components/site/rsvp";
import { Alert, AlertDescription, AlertTitle } from "~/components/ui/alert";
import { Badge } from "~/components/ui/badge";
import { getChapterEvents, type PublicEvent } from "~/data/chapter-events";
import { discord, instagram, joinHref } from "~/data/site";
import { googleCalendarUrl } from "~/lib/calendar";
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
  children,
}: {
  title: string;
  children: React.ReactNode;
}) {
  return (
    <Alert
      role="note"
      className="border-hairline bg-cream border-t-gold max-w-measure gap-y-3 rounded-xl border-t-2 px-6 py-7"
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
    <li className="grid gap-x-10 gap-y-3 py-8 sm:grid-cols-[minmax(0,15rem)_1fr]">
      <div>
        <p className="text-ink-muted text-eyebrow tracking-masthead font-semibold uppercase">
          {event.displayDate}
        </p>
        {event.location && (
          <Badge
            variant="outline"
            className="border-hairline text-ink-muted text-body-sm mt-2 rounded-md px-2.5 py-1 font-normal"
          >
            {event.location}
          </Badge>
        )}
      </div>
      <div className="min-w-0">
        <h4 className="font-display text-navy text-h3 font-bold">
          <Link
            href={eventPagePath(event.id)}
            className="decoration-gold hover:underline hover:decoration-2 hover:underline-offset-4"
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
                      </TextLink>
                    </RsvpControl>
                  )}
                  <TextLink href={eventPagePath(event.id)}>
                    Event details
                  </TextLink>
                  <TextLink href={googleCalendarUrl(event)} external>
                    Add to Google Calendar
                  </TextLink>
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
            </EmptyState>
          </div>
        )}

        <div className="border-hairline mt-10 border-t pt-4">
          <TextLink href="/events#past">See the archive</TextLink>
        </div>
      </Section>

      {/* The site nav links straight to #past, so the section renders even when
          the live archive is empty rather than dropping the anchor. */}
      <Section id="past" title="What we have run." tone="cream">
        {past.length > 0 ? (
          <div className="space-y-10">
            {groupByYear(past).map((group) => (
              <div key={group.year}>
                <h3 className="font-display text-navy text-h3 font-bold">
                  {group.year}
                </h3>
                <ul
                  role="list"
                  className="border-hairline divide-hairline mt-6 divide-y border-y"
                >
                  {group.events.map((event) => (
                    <ArchiveRow key={event.id} event={event} />
                  ))}
                </ul>
              </div>
            ))}
          </div>
        ) : (
          <EmptyState title="Nothing in the archive yet.">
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
