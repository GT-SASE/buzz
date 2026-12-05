/**
 * Chapter calendar, Atlanta time. A school year runs August through July and
 * holds two semesters: fall (Aug-Dec) and spring (Jan-Jul). Summer counts as
 * spring so there is never a gap with no current term. The Go service has the
 * same rules (`sites/backend/internal/terms`) for what it stores and counts.
 */

import { CHAPTER_ZONE } from "./event-time";

function atlantaParts(at: Date) {
  const parts = new Intl.DateTimeFormat("en-US", {
    timeZone: CHAPTER_ZONE,
    hour12: false,
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
  }).formatToParts(at);
  const get = (type: Intl.DateTimeFormatPartTypes) =>
    Number(parts.find((part) => part.type === type)?.value ?? 0);
  return { year: get("year"), month: get("month") };
}

function atlantaOffsetMs(at: Date) {
  const parts = new Intl.DateTimeFormat("en-US", {
    timeZone: CHAPTER_ZONE,
    hour12: false,
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
  }).formatToParts(at);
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

/** Midnight on that Atlanta calendar day. */
function atlantaStartOfDay(year: number, month: number, day: number) {
  const guess = new Date(Date.UTC(year, month - 1, day, 0, 0, 0));
  const once = new Date(guess.getTime() - atlantaOffsetMs(guess));
  return new Date(guess.getTime() - atlantaOffsetMs(once));
}

/** August 1st of the school year `now` falls in. */
function schoolYearStart(now: Date) {
  const { year, month } = atlantaParts(now);
  return atlantaStartOfDay(month >= 8 ? year : year - 1, 8, 1);
}

/** `2026-2027`. Rolls over on August 1st. */
export function schoolYear(now: Date) {
  const start = schoolYearStart(now).getUTCFullYear();
  return `${start}-${start + 1}`;
}

/** `fall-2026` or `spring-2027`. Rolls over on August 1st and January 1st. */
export function semester(now: Date) {
  const parts = new Intl.DateTimeFormat("en-US", {
    timeZone: CHAPTER_ZONE,
    year: "numeric",
    month: "numeric",
  }).formatToParts(now);
  const year = Number(parts.find((part) => part.type === "year")?.value);
  const month = Number(parts.find((part) => part.type === "month")?.value);
  return month >= 8 ? `fall-${year}` : `spring-${year}`;
}

/** `spring-2027` -> `fall-2026`, `fall-2027` -> `spring-2027`. */
export function previousSemester(id: string) {
  const [term, yearText] = id.split("-");
  const year = Number(yearText);
  return term === "fall" ? `spring-${year}` : `fall-${year - 1}`;
}

/** `Fall 2026`. */
export function semesterLabel(id: string) {
  const [term, year] = id.split("-");
  return `${term === "fall" ? "Fall" : "Spring"} ${year}`;
}
