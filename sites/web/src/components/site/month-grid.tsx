import { ChevronLeft, ChevronRight } from "lucide-react";
import Link from "next/link";

import { eventMonthPath, eventPagePath } from "~/app/portal/_lib/paths";
import { EventTicket } from "~/components/site/home-sections";
import { SubscribeLinks } from "~/components/site/subscribe-links";
import type { PublicEvent } from "~/data/chapter-events";
import {
  dayLabel,
  eventEnd,
  formatClock,
  localDateKey,
  monthGrid,
  monthKeyOf,
  monthLabel,
  shiftMonth,
  type GridDay,
  type GridEntry,
  type MonthBounds,
  type MonthKey,
  type SpanEvent,
} from "~/lib/event-time";
import { cn } from "~/lib/utils";

const weekdays = [
  { short: "Sun", long: "Sunday" },
  { short: "Mon", long: "Monday" },
  { short: "Tue", long: "Tuesday" },
  { short: "Wed", long: "Wednesday" },
  { short: "Thu", long: "Thursday" },
  { short: "Fri", long: "Friday" },
  { short: "Sat", long: "Saturday" },
] as const;

/** What to print beside a title on a given day. */
function when(entry: GridEntry<SpanEvent>) {
  const { event, startsHere, endsHere } = entry;
  if (event.reminder) return "All day";
  if (!startsHere) return `Until ${formatClock(eventEnd(event))}`;
  const start = formatClock(event.startsAt);
  return endsHere ? start : `${start}, runs past midnight`;
}

/** The blocks in a cell of the full grid: gold, or plain for a reminder. */
function Entries({ entries }: { entries: GridEntry<SpanEvent>[] }) {
  return (
    <ul role="list" className="mt-2 space-y-1.5">
      {entries.map((entry) => (
        <li key={entry.event.id}>
          <Link
            href={eventPagePath(entry.event.id)}
            className={cn(
              "text-navy-deep block min-h-11 rounded-lg p-1.5 leading-tight transition-[translate,box-shadow,background-color,color] duration-150 lg:p-2.5",
              entry.event.reminder
                ? "bg-cream hover:bg-sand active:bg-sand"
                : "bg-gold-bright active:bg-navy-deep active:text-gold-bright hover:shadow-[4px_4px_0_var(--navy-deep)] active:shadow-none motion-safe:hover:-translate-x-0.5 motion-safe:hover:-translate-y-0.5 motion-safe:active:translate-x-0 motion-safe:active:translate-y-0",
            )}
          >
            <span
              className={cn(
                "block text-[0.8125rem] break-words lg:text-[0.9375rem]",
                entry.event.reminder ? "font-semibold" : "font-extrabold",
              )}
            >
              {entry.event.title}
            </span>
            <span className="mt-1 block text-xs font-medium lg:text-[0.8125rem]">
              {when(entry)}
            </span>
          </Link>
        </li>
      ))}
    </ul>
  );
}

/** A day of the phone's month. One with events jumps to its tickets below. */
function SmallDay({
  day,
  isToday,
}: {
  day: GridDay<SpanEvent>;
  isToday: boolean;
}) {
  if (day.entries.length === 0) {
    return (
      <span
        className={cn(
          "inline-flex size-8 items-center justify-center rounded-full tabular-nums",
          isToday ? "bg-navy font-bold text-white" : "text-ink-muted",
        )}
      >
        {day.day}
        {isToday && <span className="sr-only">, today</span>}
      </span>
    );
  }
  const quiet = day.entries.every((entry) => entry.event.reminder);
  // A plain hash link leaves a history entry the router ignores, so Back sticks.
  return (
    <Link
      href={`#day-${day.key}`}
      className={cn(
        "text-navy-deep active:bg-navy-deep active:text-gold-bright mx-auto flex h-11 w-full max-w-11 items-center justify-center rounded-[0.625rem] border-2 font-black tabular-nums motion-safe:active:scale-95",
        quiet ? "border-sand bg-cream" : "border-gold-bright bg-gold-bright",
        isToday && "border-navy-deep",
      )}
    >
      <span aria-hidden="true">{day.day}</span>
      <span className="sr-only">
        {dayLabel(day.key)}
        {isToday ? ", today" : ""}:{" "}
        {day.entries.map((entry) => entry.event.title).join(", ")}
      </span>
    </Link>
  );
}

function MonthLink({
  month,
  direction,
}: {
  month: MonthKey | null;
  direction: "prev" | "next";
}) {
  // An empty cell keeps the title centred when a side has nowhere to go.
  if (!month) return <span />;
  const [name, year] = monthLabel(month).split(" ");
  const Chevron = direction === "prev" ? ChevronLeft : ChevronRight;
  return (
    <Link
      href={eventMonthPath(month)}
      rel={direction}
      className={cn(
        "border-navy-deep text-navy-deep hover:bg-navy-deep active:bg-navy inline-flex h-11 min-w-11 items-center justify-center rounded-full border-2 font-bold transition-colors duration-150 hover:text-white active:text-white motion-safe:active:scale-95 md:h-12 md:px-5 lg:px-6",
        direction === "prev" ? "justify-self-start" : "justify-self-end",
      )}
    >
      <Chevron aria-hidden="true" className="size-5 md:hidden" />
      <span className="sr-only">
        {direction === "prev" ? "Previous month, " : "Next month, "}
      </span>
      <span className="sr-only md:not-sr-only">{name}</span>
      <span className="sr-only"> {year}</span>
    </Link>
  );
}

/**
 * The top of an events page: the gold band and one month of the calendar. From
 * `md` up the month is a full table. Below that its seven columns are too narrow
 * for titles, so a small month sits over the same events as tickets. Both are in
 * the HTML and CSS picks one, which keeps the page free of client code.
 */
export function EventsCalendar({
  month,
  events,
  bounds: { first, last },
  now,
}: {
  month: MonthKey;
  /** At least this month's events. Others are ignored. */
  events: readonly PublicEvent[];
  /** How far the previous and next links go. */
  bounds: MonthBounds;
  now: Date;
}) {
  const label = monthLabel(month);
  const weeks = monthGrid(month, events);
  const busyDays = weeks.flat().filter((day) => day.entries.length > 0);
  const previous = month > first ? shiftMonth(month, -1) : null;
  const next = month < last ? shiftMonth(month, 1) : null;
  const todayKey = localDateKey(now);
  const currentMonth = monthKeyOf(now);

  return (
    <>
      <header className="bg-gold-bright text-navy-deep px-5 pt-9 pb-20 sm:px-6 lg:pt-14 lg:pb-36">
        <div className="max-w-content mx-auto grid gap-5 lg:grid-cols-[minmax(0,1fr)_25rem] lg:items-end lg:gap-12">
          <div className="@container">
            <h1 className="font-poster text-[clamp(3.5rem,23cqi,11rem)] leading-[0.86]">
              Events
            </h1>
          </div>
          <div>
            <p className="text-lead max-w-measure leading-normal">
              General body meetings, workshops, socials, and conferences. Open
              to all Georgia Tech students unless noted.
            </p>
            <SubscribeLinks />
          </div>
        </div>
      </header>

      <div className="px-5 sm:px-6">
        <div className="max-w-content border-navy-deep text-navy-deep @container relative mx-auto -mt-14 rounded-[1.125rem] border-2 bg-white shadow-[6px_6px_0_var(--navy-deep)] md:shadow-[10px_10px_0_var(--navy-deep)] lg:-mt-24">
          <nav
            aria-label="Month"
            className="grid grid-cols-[2.75rem_minmax(0,1fr)_2.75rem] items-center gap-2 px-2 py-3 md:grid-cols-[1fr_auto_1fr] md:gap-4 md:px-7 md:py-6"
          >
            <MonthLink month={previous} direction="prev" />
            <div className="text-center">
              <h2 className="font-poster text-[clamp(1.25rem,7cqi,1.75rem)] leading-none md:text-[clamp(2rem,5.5cqi,3.25rem)]">
                {label}
              </h2>
              {currentMonth !== month && (
                <Link
                  href={eventMonthPath(currentMonth)}
                  className="text-navy decoration-gold-bright hover:text-gold-ink active:text-navy-deep text-eyebrow tracking-caps mt-1 inline-flex min-h-11 items-center font-semibold uppercase underline decoration-2 underline-offset-4"
                >
                  Jump to {monthLabel(currentMonth)}
                </Link>
              )}
            </div>
            <MonthLink month={next} direction="next" />
          </nav>

          {busyDays.length === 0 && (
            <div
              role="note"
              className="border-navy-deep bg-dino-pale border-y-2 px-5 py-6 md:border-b-0 md:px-7"
            >
              <p className="text-h3 font-black tracking-tight">
                Nothing scheduled in {label}.
              </p>
              <p className="text-body-sm mt-2">
                {previous || next
                  ? "Check another month above, or look through past events."
                  : "Dates go up here as soon as the board confirms rooms."}
              </p>
              <p className="mt-2">
                <Link
                  href="/events#past"
                  className="decoration-gold-bright hover:text-gold-ink active:text-navy text-body-sm inline-flex min-h-11 items-center font-bold underline decoration-2 underline-offset-4"
                >
                  See past events
                </Link>
              </p>
            </div>
          )}

          <table className="text-body-sm hidden w-full table-fixed border-collapse md:table">
            <caption className="sr-only">Events in {label}</caption>
            <thead>
              <tr>
                {weekdays.map((weekday) => (
                  <th
                    key={weekday.short}
                    scope="col"
                    className="bg-navy-deep px-2 py-3 text-left text-sm font-bold text-white lg:px-3.5"
                  >
                    <span aria-hidden="true" className="lg:hidden">
                      {weekday.short}
                    </span>
                    <span className="sr-only lg:not-sr-only">
                      {weekday.long}
                    </span>
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {weeks.map((week) => (
                <tr key={week[0]!.key}>
                  {week.map((day) => {
                    if (!day.inMonth) {
                      return (
                        <td
                          key={day.key}
                          className="border-sand bg-cream/55 border-t border-l first:border-l-0"
                        />
                      );
                    }
                    const isToday = day.key === todayKey;
                    const hasEvents = day.entries.length > 0;
                    return (
                      <td
                        key={day.key}
                        aria-current={isToday ? "date" : undefined}
                        className={cn(
                          "border-sand h-32 border-t border-l p-1.5 align-top first:border-l-0 lg:p-3",
                          isToday && "bg-dino-pale",
                        )}
                      >
                        <p className="flex">
                          <span
                            aria-hidden="true"
                            className={cn(
                              "tabular-nums",
                              hasEvents
                                ? "text-[1.625rem]/none font-black tracking-tight"
                                : "text-ink-muted text-base/none font-semibold",
                              isToday &&
                                "bg-navy inline-flex size-8 items-center justify-center rounded-full text-base/none text-white",
                            )}
                          >
                            {day.day}
                          </span>
                          <span className="sr-only">
                            {dayLabel(day.key)}
                            {isToday ? ", today" : ""}
                          </span>
                        </p>
                        {hasEvents && <Entries entries={day.entries} />}
                      </td>
                    );
                  })}
                </tr>
              ))}
            </tbody>
          </table>

          <div className="px-1 md:hidden">
            <table className="w-full table-fixed border-collapse text-center">
              <caption className="sr-only">Events in {label}</caption>
              <thead>
                <tr>
                  {weekdays.map((weekday) => (
                    <th
                      key={weekday.short}
                      scope="col"
                      className="text-ink-muted text-eyebrow py-1.5 font-bold"
                    >
                      <span aria-hidden="true">{weekday.short}</span>
                      <span className="sr-only">{weekday.long}</span>
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {weeks.map((week) => (
                  <tr key={week[0]!.key}>
                    {week.map((day) => (
                      <td
                        key={day.key}
                        aria-current={
                          day.inMonth && day.key === todayKey
                            ? "date"
                            : undefined
                        }
                        className="h-12"
                      >
                        {day.inMonth && (
                          <SmallDay day={day} isToday={day.key === todayKey} />
                        )}
                      </td>
                    ))}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>

          <p className="border-sand text-ink-muted text-body-sm border-t px-4 py-3 text-center md:px-7 md:text-left">
            All times Eastern (ET)
          </p>
        </div>

        {busyDays.length > 0 && (
          <ol role="list" className="grid gap-3 pt-8 md:hidden">
            {busyDays.map((day) => (
              <li key={day.key} id={`day-${day.key}`}>
                {day.key === todayKey && (
                  <p className="bg-navy text-eyebrow tracking-caps mb-2 w-fit rounded-full px-2.5 py-0.5 font-semibold text-white uppercase">
                    Today
                  </p>
                )}
                <ul role="list" className="grid gap-3">
                  {day.entries.map((entry) => (
                    <li key={entry.event.id}>
                      <EventTicket
                        framed
                        event={entry.event}
                        day={day.key}
                        time={when(entry)}
                      />
                    </li>
                  ))}
                </ul>
              </li>
            ))}
          </ol>
        )}
      </div>
    </>
  );
}
