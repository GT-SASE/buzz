import Link from "next/link";

import { eventMonthPath, eventPagePath } from "~/app/portal/_lib/paths";
import {
  dayLabel,
  eventEnd,
  formatClock,
  monthLabel,
  type GridDay,
  type GridEntry,
  type MonthKey,
  type SpanEvent,
} from "~/lib/event-time";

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

function Entries({ entries }: { entries: GridEntry<SpanEvent>[] }) {
  return (
    <ul role="list" className="space-y-1.5">
      {entries.map((entry) => (
        <li key={entry.event.id}>
          <Link
            href={eventPagePath(entry.event.id)}
            className={`group block rounded-r-md border-l-2 px-2 py-1.5 leading-snug transition-colors ${
              entry.event.reminder
                ? "border-hairline bg-cream/55 hover:bg-cream"
                : "border-gold-bright bg-cream/85 hover:bg-cream"
            }`}
          >
            <span className="text-navy decoration-gold group-hover:text-gold-ink block font-semibold break-words group-hover:underline group-hover:decoration-2 group-hover:underline-offset-2">
              {entry.event.title}
            </span>
            <span className="text-ink-muted mt-0.5 block text-xs">
              {when(entry)}
            </span>
          </Link>
        </li>
      ))}
    </ul>
  );
}

function AgendaEntries({ entries }: { entries: GridEntry<SpanEvent>[] }) {
  return (
    <ul role="list" className="space-y-3">
      {entries.map((entry) => (
        <li key={entry.event.id}>
          <Link
            href={eventPagePath(entry.event.id)}
            className={`border-hairline hover:bg-cream bg-paper group flex min-h-11 items-center justify-between gap-4 rounded-lg border border-l-4 px-4 py-3 transition-colors ${
              entry.event.reminder
                ? "border-l-hairline"
                : "border-l-gold-bright"
            }`}
          >
            <span className="min-w-0">
              <span className="text-navy group-hover:text-gold-ink text-body block leading-snug font-semibold break-words">
                {entry.event.title}
              </span>
              <span className="text-ink-muted text-body-sm mt-0.5 block">
                {when(entry)}
              </span>
            </span>
            <span
              aria-hidden="true"
              className="text-navy shrink-0 text-sm font-semibold transition-transform group-hover:translate-x-0.5"
            >
              &rarr;
            </span>
          </Link>
        </li>
      ))}
    </ul>
  );
}

function MonthLink({
  month,
  direction,
}: {
  month: MonthKey | null;
  direction: "prev" | "next";
}) {
  // Keep the slot on sm+ so the title stays centred when a side has nowhere to go.
  if (!month) {
    return (
      <span aria-hidden="true" className="hidden sm:inline-block sm:min-w-36" />
    );
  }
  const label = monthLabel(month);
  return (
    <Link
      href={eventMonthPath(month)}
      rel={direction}
      className="text-navy decoration-gold hover:text-gold-ink text-body-sm inline-flex min-h-11 items-center gap-2 font-semibold underline decoration-2 underline-offset-4 transition data-[direction=next]:justify-end sm:min-w-36"
      data-direction={direction}
    >
      {direction === "prev" && <span aria-hidden="true">&larr;</span>}
      <span>
        <span className="sr-only">
          {direction === "prev" ? "Previous month, " : "Next month, "}
        </span>
        {label}
      </span>
      {direction === "next" && <span aria-hidden="true">&rarr;</span>}
    </Link>
  );
}

/**
 * One month of the calendar. From `md` up it is a real table, so a screen
 * reader gets row and column headers; below that the seven columns would be
 * unreadably narrow, so it is a plain agenda of the days that have events. Both
 * are in the HTML and CSS picks one, which keeps the page free of client code.
 */
export function MonthGrid({
  month,
  weeks,
  previous,
  next,
  todayKey,
  currentMonth,
}: {
  month: MonthKey;
  weeks: GridDay<SpanEvent>[][];
  previous: MonthKey | null;
  next: MonthKey | null;
  todayKey?: string;
  currentMonth?: MonthKey;
}) {
  const label = monthLabel(month);
  const busyDays = weeks.flat().filter((day) => day.entries.length > 0);
  const showCurrentJump = Boolean(currentMonth && currentMonth !== month);

  return (
    <div>
      <nav
        aria-label="Month"
        className="mb-4 flex flex-wrap items-center justify-between gap-x-4 gap-y-2 sm:flex-nowrap"
      >
        <MonthLink month={previous} direction="prev" />
        {/* On a phone the title takes its own row above the two links. */}
        <div className="order-first w-full text-center sm:order-none sm:w-auto">
          <h2 className="font-display text-navy text-h3 font-bold">{label}</h2>
          {showCurrentJump && currentMonth && (
            <Link
              href={eventMonthPath(currentMonth)}
              className="text-navy decoration-gold hover:text-gold-ink text-eyebrow tracking-caps mt-1 inline-flex min-h-11 items-center font-semibold uppercase underline decoration-2 underline-offset-4 transition sm:min-h-0"
            >
              Jump to {monthLabel(currentMonth)}
            </Link>
          )}
        </div>
        <MonthLink month={next} direction="next" />
      </nav>

      <p className="text-ink-muted text-eyebrow tracking-caps mb-6 font-semibold uppercase">
        All times Eastern (ET)
      </p>

      {busyDays.length === 0 && (
        <div
          role="note"
          className="border-hairline border-t-gold bg-cream max-w-measure mb-8 rounded-xl border border-t-2 px-6 py-6"
        >
          <p className="font-display text-navy text-h3 font-bold">
            Nothing scheduled in {label}.
          </p>
          <p className="text-ink-muted text-body-sm mt-2 leading-relaxed">
            {previous || next
              ? "Check another month above, or view the full list and past archive."
              : "Dates go up here as soon as the board confirms rooms."}
          </p>
          <p className="mt-3">
            <Link
              href="/events"
              className="text-navy decoration-gold hover:text-gold-ink text-body-sm inline-flex min-h-11 items-center font-semibold underline decoration-2 underline-offset-4 transition"
            >
              See all events and the archive
            </Link>
          </p>
        </div>
      )}

      <table className="border-hairline text-body-sm hidden w-full table-fixed border-collapse border md:table">
        <caption className="sr-only">Events in {label}</caption>
        <thead>
          <tr>
            {weekdays.map((weekday) => (
              <th
                key={weekday.short}
                scope="col"
                className="border-hairline bg-cream text-ink-muted text-eyebrow tracking-masthead border px-2.5 py-2.5 text-left font-semibold uppercase"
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
              {week.map((day) => {
                if (!day.inMonth) {
                  return (
                    <td
                      key={day.key}
                      className="border-hairline bg-cream/55 border"
                    />
                  );
                }
                const isToday = day.key === todayKey;
                const hasEvents = day.entries.length > 0;
                return (
                  <td
                    key={day.key}
                    aria-current={isToday ? "date" : undefined}
                    className={`border-hairline h-32 min-w-0 border p-2 align-top ${
                      isToday ? "bg-dino-pale/45" : ""
                    }`}
                  >
                    <p className="mb-1.5 flex items-center gap-1.5">
                      <span
                        aria-hidden="true"
                        className={
                          isToday
                            ? "bg-navy inline-flex size-7 items-center justify-center rounded-full text-xs font-bold text-white"
                            : hasEvents
                              ? "text-navy text-body-sm font-bold"
                              : "text-ink-muted text-body-sm font-medium"
                        }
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

      {busyDays.length > 0 && (
        <ol
          role="list"
          className="border-hairline divide-hairline divide-y border-y md:hidden"
        >
          {busyDays.map((day) => {
            const isToday = day.key === todayKey;
            return (
              <li key={day.key} className="py-5">
                <h3 className="font-display text-navy text-h3 mb-3 flex flex-wrap items-center gap-2.5 font-bold">
                  <time dateTime={day.key}>{dayLabel(day.key)}</time>
                  {isToday && (
                    <span className="bg-navy text-eyebrow tracking-caps rounded-full px-2.5 py-0.5 font-sans font-semibold text-white uppercase">
                      Today
                    </span>
                  )}
                </h3>
                <AgendaEntries entries={day.entries} />
              </li>
            );
          })}
        </ol>
      )}
    </div>
  );
}
