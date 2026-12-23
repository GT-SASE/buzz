/**
 * The home page's pieces: event tickets (the events calendar lists them too),
 * the month beside them, and the program cards. All server markup. Hover, press
 * and the link between a home ticket and its day are CSS (`.home-*` in
 * globals.css).
 */

import Image, { type StaticImageData } from "next/image";
import Link from "next/link";

import { eventMonthPath, eventPagePath } from "~/app/portal/_lib/paths";
import {
  dayLabel,
  formatClock,
  localDateKey,
  monthGrid,
  monthLabel,
  type GridDay,
  type MonthKey,
  type SpanEvent,
} from "~/lib/event-time";
import { cn } from "~/lib/utils";

/** Sits on a hard navy shadow, lifts on hover and is pushed onto it on press. */
const raised =
  "shadow-[4px_4px_0_var(--navy-deep)] transition-[translate,box-shadow] duration-150 hover:shadow-[7px_7px_0_var(--navy-deep)] active:shadow-none motion-safe:hover:-translate-x-0.5 motion-safe:hover:-translate-y-0.5 motion-safe:active:translate-x-1 motion-safe:active:translate-y-1 focus-visible:outline-[3px] focus-visible:outline-offset-4 focus-visible:outline-navy-deep";

// Both read a day key, which is already in the chapter's zone, as UTC.
const weekdayName = new Intl.DateTimeFormat("en-US", {
  timeZone: "UTC",
  weekday: "short",
});
const monthName = new Intl.DateTimeFormat("en-US", {
  timeZone: "UTC",
  month: "short",
});

/** The two half circles cut where the stub tears off, in the ground's colour. */
const notches =
  "before:absolute before:-top-3 before:-right-[13px] before:size-6 before:rounded-full before:bg-dino-pale after:absolute after:-right-[13px] after:-bottom-3 after:size-6 after:rounded-full after:bg-dino-pale";

export function EventTicket({
  event,
  slot,
  day = localDateKey(event.startsAt),
  time = formatClock(event.startsAt),
  framed = false,
}: {
  event: {
    id: string;
    title: string;
    location: string | null;
    description: string | null;
    startsAt: Date;
    /** A campus listing SASE did not host, set quieter. */
    reminder?: boolean;
  };
  /** 1 to 4 on the home page: pairs the ticket with its day in the calendar. */
  slot?: number;
  /** The day listed. It is not the start day once an event passes midnight. */
  day?: string;
  time?: string;
  /** The month list's look: a navy edge on pale, and no description. */
  framed?: boolean;
}) {
  const date = new Date(day);
  const quiet = event.reminder === true;
  return (
    <Link
      href={eventPagePath(event.id)}
      data-ticket={slot}
      className={cn(
        "home-ticket text-navy-deep relative grid min-h-28 grid-cols-[5.5rem_1fr] rounded-[0.875rem] bg-white sm:min-h-36 sm:grid-cols-[9.5rem_1fr] xl:grid-cols-[10.5rem_1fr_auto]",
        framed && "border-navy-deep bg-dino-pale border-2",
        quiet
          ? "border-sand bg-paper hover:bg-cream active:bg-cream transition-colors"
          : raised,
      )}
    >
      <time
        dateTime={day}
        className={cn(
          "relative flex flex-col items-center justify-center gap-1 border-r-2 border-dashed px-2 py-4 sm:flex-row sm:gap-3",
          quiet ? "border-sand text-ink-muted" : "border-navy",
          !framed && notches,
        )}
      >
        <span className="sr-only">{dayLabel(day)}</span>
        <span
          aria-hidden="true"
          className="font-poster text-[2.75rem] leading-none tabular-nums sm:text-[clamp(3.5rem,5vw,4.5rem)]"
        >
          {date.getUTCDate()}
        </span>
        <span
          aria-hidden="true"
          className="text-center font-mono text-sm leading-tight sm:text-left"
        >
          {weekdayName.format(date)}
          <br />
          {monthName.format(date)}
        </span>
      </time>
      <div className="flex min-w-0 flex-col justify-center px-4 py-4 sm:px-7 sm:py-5">
        <h3
          className={cn(
            "text-[clamp(1.25rem,2.6vw,2rem)] leading-[1.05] font-black tracking-tight break-words",
            quiet && "font-semibold",
          )}
        >
          {event.title}
        </h3>
        <p className="text-ink-muted text-body-sm mt-2 break-words">
          {[time, event.location].filter(Boolean).join(", ")}
        </p>
        {!framed && event.description && (
          <p className="text-body-sm mt-1 line-clamp-2 break-words">
            {event.description}
          </p>
        )}
      </div>
      <span
        aria-hidden="true"
        className="border-gold-bright mr-7 hidden self-center border-b-[3px] pb-0.5 font-bold whitespace-nowrap xl:block"
      >
        Event details
      </span>
    </Link>
  );
}

const weekdays = [
  ["Sun", "Sunday"],
  ["Mon", "Monday"],
  ["Tue", "Tuesday"],
  ["Wed", "Wednesday"],
  ["Thu", "Thursday"],
  ["Fri", "Friday"],
  ["Sat", "Saturday"],
] as const;

function CalendarDay({
  day,
  month,
  tickets,
}: {
  day: GridDay<SpanEvent>;
  month: MonthKey;
  tickets: readonly { id: string }[];
}) {
  // A late event also has an entry on the next day; it belongs to the first.
  const events = day.entries
    .filter((entry) => entry.startsHere)
    .map((entry) => entry.event);
  const [first] = events;
  if (!first) {
    return (
      <span className="text-ink-muted text-body-sm tabular-nums">
        {day.day}
      </span>
    );
  }
  const slots = events
    .map((event) => tickets.findIndex((ticket) => ticket.id === event.id) + 1)
    .filter((slot) => slot > 0);
  return (
    <Link
      href={
        events.length === 1 ? eventPagePath(first.id) : eventMonthPath(month)
      }
      data-tickets={slots.length > 0 ? slots.join(" ") : undefined}
      className="home-day border-navy-deep bg-gold-bright text-navy-deep hover:bg-navy-deep hover:text-gold-bright active:bg-navy flex h-11 w-full items-center justify-center rounded-lg border-2 font-black tabular-nums transition-colors duration-150 active:text-white motion-safe:active:scale-95"
    >
      <span aria-hidden="true">{day.day}</span>
      <span className="sr-only">
        {dayLabel(day.key)}: {events.map((event) => event.title).join(", ")}
      </span>
    </Link>
  );
}

/** One month, small. A day with events links to the event, or to the month. */
export function HomeCalendar({
  month,
  events,
  tickets,
}: {
  month: MonthKey;
  events: readonly SpanEvent[];
  /** The events listed as tickets, in ticket order. */
  tickets: readonly { id: string }[];
}) {
  return (
    <div className="@container rounded-[1.125rem] bg-white p-1 shadow-[4px_4px_0_var(--navy-deep)] sm:p-4">
      <table className="w-full table-fixed border-collapse text-center">
        <caption>
          <Link
            href={eventMonthPath(month)}
            className="font-poster text-navy-deep decoration-navy-deep hover:decoration-gold-bright active:text-navy inline-flex min-h-11 items-center rounded-md px-2 py-2 text-[clamp(1.5rem,10cqi,2.25rem)] leading-none underline decoration-4 underline-offset-8"
          >
            {monthLabel(month)}
          </Link>
        </caption>
        <thead>
          <tr>
            {weekdays.map(([short, long]) => (
              <th
                key={short}
                scope="col"
                className="text-ink-muted text-eyebrow py-2 font-semibold"
              >
                <span aria-hidden="true">{short}</span>
                <span className="sr-only">{long}</span>
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {monthGrid(month, events).map((week) => (
            <tr key={week[0]!.key}>
              {week.map((day) => (
                <td key={day.key} className="h-12 py-px sm:px-px">
                  {day.inMonth && (
                    <CalendarDay day={day} month={month} tickets={tickets} />
                  )}
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

/**
 * A program as one link: the picture above, the words on solid navy below, so
 * no face sits under text and the contrast never depends on the photo.
 */
export function ProgramPlate({
  href,
  title,
  body,
  photo,
  sizes,
  titleClassName,
  photoClassName,
}: {
  href: string;
  title: string;
  body: string;
  photo: { src: StaticImageData; position: string } | null;
  sizes: string;
  titleClassName: string;
  photoClassName?: string;
}) {
  return (
    <Link
      href={href}
      className={cn(
        "group bg-navy-deep relative flex h-full flex-col overflow-hidden rounded-[1.125rem] text-white after:pointer-events-none after:absolute after:inset-2 after:rounded-[0.7rem] after:border-2 after:transition-colors",
        photo
          ? "hover:after:border-gold-bright active:after:border-gold-bright after:border-white/70"
          : "after:border-gold-bright hover:after:border-white active:after:border-white",
        raised,
      )}
    >
      {photo ? (
        <div
          className={cn(
            "relative min-h-48 flex-1 overflow-hidden",
            photoClassName,
          )}
        >
          <Image
            src={photo.src}
            alt=""
            fill
            sizes={sizes}
            placeholder="blur"
            className="object-cover motion-safe:transition-transform motion-safe:duration-300 motion-safe:group-hover:scale-[1.04]"
            style={{ objectPosition: photo.position }}
          />
          <div
            aria-hidden="true"
            className="from-navy-deep absolute inset-x-0 -bottom-px h-1/4 bg-linear-to-t to-transparent"
          />
        </div>
      ) : (
        <div className="min-h-20 flex-1" />
      )}
      <div className="@container px-6 pt-3 pb-7">
        <h3 className={cn("font-poster", titleClassName, "leading-[0.92]")}>
          {title}
        </h3>
        <p className="text-body mt-3">{body}</p>
      </div>
    </Link>
  );
}
