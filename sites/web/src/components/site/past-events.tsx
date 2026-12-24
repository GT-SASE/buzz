import Link from "next/link";

import { eventPagePath } from "~/app/portal/_lib/paths";
import type { PublicEvent } from "~/data/chapter-events";
import { CHAPTER_ZONE, localDateKey } from "~/lib/event-time";

const shortDate = new Intl.DateTimeFormat("en-US", {
  month: "short",
  day: "numeric",
  timeZone: CHAPTER_ZONE,
});

/**
 * One school year's past events as ruled lines, in the order given. Each
 * title's link covers its whole row. `heading` is the titles' level, one below
 * the heading the list sits under.
 */
export function PastEventList({
  events,
  heading: Heading,
}: {
  events: readonly PublicEvent[];
  heading: "h2" | "h4";
}) {
  return (
    <ul role="list" className="border-navy-deep border-b-2">
      {events.map((event) => (
        <li
          key={event.id}
          className="border-navy-deep hover:bg-dino-pale active:bg-dino-pale relative grid grid-cols-[3.875rem_minmax(0,1fr)] content-start items-baseline gap-x-2.5 gap-y-1 border-t-2 py-4 sm:grid-cols-[5rem_minmax(0,1fr)_minmax(0,14rem)] sm:gap-x-5 sm:px-1.5 sm:py-5"
        >
          <time
            dateTime={localDateKey(event.startsAt)}
            className="text-navy text-body-sm font-bold"
          >
            {shortDate.format(event.startsAt)}
          </time>
          <Heading className="text-[clamp(1.125rem,2vw,1.5rem)] leading-tight font-black tracking-tight break-words">
            <Link
              href={eventPagePath(event.id)}
              className="decoration-gold-bright underline-offset-4 after:absolute after:inset-0 hover:underline hover:decoration-[3px]"
            >
              {event.title}
            </Link>
          </Heading>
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
      ))}
    </ul>
  );
}
