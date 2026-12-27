/**
 * Portal date formatting.
 *
 * The time zone is pinned to Atlanta rather than left to the runtime: these
 * strings render on the server and again in the browser, and a member on a
 * laptop still set to another zone would otherwise see a different start time
 * than the one printed on the poster.
 */
import { CHAPTER_ZONE } from "~/lib/event-time";

const dateAndTime = new Intl.DateTimeFormat("en-US", {
  weekday: "short",
  month: "short",
  day: "numeric",
  hour: "numeric",
  minute: "2-digit",
  timeZone: CHAPTER_ZONE,
});

const dateOnly = new Intl.DateTimeFormat("en-US", {
  month: "short",
  day: "numeric",
  year: "numeric",
  timeZone: CHAPTER_ZONE,
});

function asRenderableDate(value: Date | string | number) {
  const date = value instanceof Date ? value : new Date(value);
  return Number.isNaN(date.getTime()) ? null : date;
}

const dateTimeAndYear = new Intl.DateTimeFormat("en-US", {
  weekday: "short",
  month: "short",
  day: "numeric",
  year: "numeric",
  hour: "numeric",
  minute: "2-digit",
  timeZone: CHAPTER_ZONE,
});

const yearOnly = new Intl.DateTimeFormat("en-US", {
  year: "numeric",
  timeZone: CHAPTER_ZONE,
});

export function formatEventTime(value: Date | string | number) {
  const date = asRenderableDate(value);
  if (!date) return "—";
  return yearOnly.format(date) === yearOnly.format(new Date())
    ? dateAndTime.format(date)
    : dateTimeAndYear.format(date);
}

const weekdayAndDay = new Intl.DateTimeFormat("en-US", {
  weekday: "short",
  month: "short",
  day: "numeric",
  timeZone: CHAPTER_ZONE,
});

/** "Sat, Jan 23", with the year when it is not this one. */
export function formatDay(value: Date | string | number) {
  const date = asRenderableDate(value);
  if (!date) return "—";
  return yearOnly.format(date) === yearOnly.format(new Date())
    ? weekdayAndDay.format(date)
    : `${weekdayAndDay.format(date)}, ${yearOnly.format(date)}`;
}

const clock = new Intl.DateTimeFormat("en-US", {
  hour: "numeric",
  minute: "2-digit",
  timeZone: CHAPTER_ZONE,
});

/** "6:30 PM". */
export function formatClock(value: Date | string | number) {
  const date = asRenderableDate(value);
  return date ? clock.format(date) : "—";
}

const shortMonth = new Intl.DateTimeFormat("en-US", {
  month: "short",
  year: "numeric",
  timeZone: CHAPTER_ZONE,
});

/** "Aug 2026", where the long month does not fit. */
export function formatShortMonth(value: Date | string | number) {
  const date = asRenderableDate(value);
  return date ? shortMonth.format(date) : "—";
}

const deadline = new Intl.DateTimeFormat("en-US", {
  weekday: "short",
  month: "short",
  day: "numeric",
  year: "numeric",
  hour: "numeric",
  minute: "2-digit",
  timeZoneName: "short",
  timeZone: CHAPTER_ZONE,
});

/** "Fri, May 1, 2026, 5:00 PM EDT", for close dates next to "(Atlanta time)" inputs. */
export function formatDeadline(value: Date | string | number) {
  const date = asRenderableDate(value);
  return date ? deadline.format(date) : "—";
}

export function formatDate(value: Date | string | number) {
  const date = asRenderableDate(value);
  return date ? dateOnly.format(date) : "—";
}

const monthAndYear = new Intl.DateTimeFormat("en-US", {
  month: "long",
  year: "numeric",
  timeZone: CHAPTER_ZONE,
});

/** "August 2026", for the membership card. */
export function formatMonth(value: Date | string | number) {
  const date = asRenderableDate(value);
  return date ? monthAndYear.format(date) : "—";
}

const localInput = new Intl.DateTimeFormat("en-CA", {
  year: "numeric",
  month: "2-digit",
  day: "2-digit",
  hour: "2-digit",
  minute: "2-digit",
  // Not `hour12: false`: some browsers then write midnight as 24.
  hourCycle: "h23",
  timeZone: CHAPTER_ZONE,
});

/** For a datetime-local input, which wants "YYYY-MM-DDTHH:mm" in Atlanta time. */
export function toLocalInputValue(value: Date) {
  const parts = localInput.formatToParts(value);

  const get = (type: Intl.DateTimeFormatPartTypes) =>
    parts.find((part) => part.type === type)?.value ?? "00";

  return `${get("year")}-${get("month")}-${get("day")}T${get("hour")}:${get("minute")}`;
}

/** "2026-10-14 19:05" in Atlanta time, for a CSV cell. */
export function formatCsvTime(value: Date) {
  return toLocalInputValue(value).replace("T", " ");
}

const zoneParts = new Intl.DateTimeFormat("en-US", {
  timeZone: CHAPTER_ZONE,
  hourCycle: "h23",
  year: "numeric",
  month: "2-digit",
  day: "2-digit",
  hour: "2-digit",
  minute: "2-digit",
  second: "2-digit",
});

/** How far ahead of UTC the zone was at a given instant, in milliseconds. */
function zoneOffsetMs(at: Date) {
  const parts = zoneParts.formatToParts(at);

  const get = (type: Intl.DateTimeFormatPartTypes) =>
    Number(parts.find((part) => part.type === type)?.value ?? 0);

  const asIfUtc = Date.UTC(
    get("year"),
    get("month") - 1,
    get("day"),
    get("hour") % 24,
    get("minute"),
    get("second"),
  );

  return asIfUtc - at.getTime();
}

/**
 * The inverse of `toLocalInputValue`.
 *
 * A `datetime-local` input hands back a bare wall clock with no zone, and
 * `new Date(...)` on it would resolve against whatever zone the officer's
 * laptop is set to. Everything here is Atlanta time, so the typed value is
 * interpreted as Atlanta and converted to a real instant. The second pass
 * settles the two hours a year when the offset changes across the guess.
 */
export function fromLocalInputValue(value: string) {
  const guess = new Date(`${value}:00Z`);
  const once = new Date(guess.getTime() - zoneOffsetMs(guess));
  return new Date(guess.getTime() - zoneOffsetMs(once));
}
