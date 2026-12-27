import type { Metadata } from "next";
import Link from "next/link";
import { notFound } from "next/navigation";

import { eventArchivePath } from "~/app/portal/_lib/paths";
import { PageHeader, Section } from "~/components/site";
import { JsonLd } from "~/components/site/json-ld";
import { PastEventList } from "~/components/site/past-events";
import { notFoundMetadata } from "~/components/site/not-found-body";
import { getEventDays, getSchoolYearEvents } from "~/data/chapter-events";
import { site } from "~/data/site";
import { isSettled } from "~/lib/event-time";
import { breadcrumbSchema, pageMetadata } from "~/lib/seo";
import { pastSchoolYears } from "~/lib/terms";

// Hourly, like /events: an event an officer edits shows up without a deploy.
export const revalidate = 3600;

type Params = { params: Promise<{ year: string }> };

/** The school years with a page: those with something behind them. */
async function archiveYears() {
  return pastSchoolYears(await getEventDays(), new Date());
}

export async function generateStaticParams() {
  return (await archiveYears()).map((year) => ({ year }));
}

export async function generateMetadata({ params }: Params): Promise<Metadata> {
  const { year } = await params;
  if (!(await archiveYears()).includes(year)) return notFoundMetadata;
  return pageMetadata({
    title: `${year} events | ${site.name}`,
    description: `Events from the ${year} school year at SASE at Georgia Tech.`,
    path: eventArchivePath(year),
  });
}

export default async function EventsArchivePage({ params }: Params) {
  const { year } = await params;
  // Checked against the list, so a made-up year never reaches the year query.
  if (!(await archiveYears()).includes(year)) notFound();

  const now = new Date();
  const events = (await getSchoolYearEvents(year))
    .filter((event) => isSettled(event, now))
    .reverse();

  return (
    <>
      <JsonLd
        data={breadcrumbSchema(`${year} events`, eventArchivePath(year))}
      />
      <PageHeader
        title={`${year} events`}
        body={`${events.length} past ${events.length === 1 ? "event" : "events"}.`}
        above={
          <nav aria-label="Breadcrumb" className="mb-4">
            <Link
              href="/events#past"
              className="text-body-sm active:text-navy inline-flex min-h-11 items-center rounded-sm font-bold underline underline-offset-4 hover:decoration-[3px]"
            >
              <span aria-hidden="true">&larr;&nbsp;</span>All events
            </Link>
          </nav>
        }
      />
      <Section className="text-navy-deep">
        <PastEventList events={events} heading="h2" />
      </Section>
    </>
  );
}
