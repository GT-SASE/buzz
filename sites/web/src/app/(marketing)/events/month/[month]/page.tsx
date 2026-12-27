import type { Metadata } from "next";
import { notFound } from "next/navigation";

import { eventMonthPath } from "~/app/portal/_lib/paths";
import { EventsCalendar } from "~/components/site/month-grid";
import { notFoundMetadata } from "~/components/site/not-found-body";
import { getEventDays, getSchoolYearEvents } from "~/data/chapter-events";
import { site } from "~/data/site";
import {
  isMonthKey,
  monthBounds,
  monthKeyOf,
  monthLabel,
  shiftMonth,
} from "~/lib/event-time";
import { pageMetadata } from "~/lib/seo";
import { schoolYearsOfMonth } from "~/lib/terms";

// Hourly, like /events: an event an officer edits shows up without a deploy.
export const revalidate = 3600;

type Params = { params: Promise<{ month: string }> };

/**
 * The months a visitor is likely to open: half a year back, a year ahead,
 * and only where events exist. Any other month in range renders on its first
 * visit and is cached from then on.
 */
export async function generateStaticParams() {
  const current = monthKeyOf(new Date());
  const bounds = monthBounds(await getEventDays(), new Date());
  const months: string[] = [];
  for (let month = shiftMonth(current, -6); month <= shiftMonth(current, 12);) {
    if (month >= bounds.first && month <= bounds.last) months.push(month);
    month = shiftMonth(month, 1);
  }
  return months.map((month) => ({ month }));
}

export async function generateMetadata({ params }: Params): Promise<Metadata> {
  const { month } = await params;
  if (!isMonthKey(month)) return notFoundMetadata;
  const label = monthLabel(month);
  return {
    ...pageMetadata({
      title: `${label} events | ${site.name}`,
      description: `SASE at Georgia Tech events in ${label}.`,
      path: eventMonthPath(month),
    }),
    // One page per month with no end: worth a visit, not worth a search
    // result. /events is the one to find.
    robots: { index: false, follow: true },
  };
}

export default async function EventsMonthPage({ params }: Params) {
  const { month } = await params;
  if (!isMonthKey(month)) notFound();

  const now = new Date();
  const bounds = monthBounds(await getEventDays(), now);
  if (month < bounds.first || month > bounds.last) notFound();

  const years = schoolYearsOfMonth(month);
  const events = (await Promise.all(years.map(getSchoolYearEvents))).flat();

  return (
    <EventsCalendar month={month} events={events} bounds={bounds} now={now} />
  );
}
