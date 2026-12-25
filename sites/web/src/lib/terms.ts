/**
 * Chapter calendar, Atlanta time. A school year runs from July 25th to the
 * next July 25th and holds two semesters: fall (July 25th to December) and
 * spring (January to July 24th). Summer counts as spring so there is never a
 * gap with no current term. The Go service has the same rules
 * (`sites/backend/internal/terms`) for what it stores and counts.
 */

import {
  isArchived,
  isSettled,
  localDateKey,
  type MonthKey,
  type SpanEvent,
} from "./event-time";

function atlantaParts(at: Date) {
  const [year, month, day] = localDateKey(at).split("-").map(Number);
  return { year: year!, month: month!, day: day! };
}

/** The day fall, and the school year with it, begins: `terms.go` has the same. */
const FALL_MONTH = 7;
const FALL_DAY = 25;

function inFall({ month, day }: { month: number; day: number }) {
  return month > FALL_MONTH || (month === FALL_MONTH && day >= FALL_DAY);
}

/** `2026-2027`. Rolls over on July 25th. */
export function schoolYear(now: Date) {
  const today = atlantaParts(now);
  const start = inFall(today) ? today.year : today.year - 1;
  return `${start}-${start + 1}`;
}

/** `2026-2027` -> `2025-2026`. */
export function previousSchoolYear(year: string) {
  const start = Number(year.slice(0, 4)) - 1;
  return `${start}-${start + 1}`;
}

/** A school year's first day, and the first day after it, in Atlanta. */
export function schoolYearDays(year: string): [from: string, until: string] {
  const start = Number(year.slice(0, 4));
  const fall = [FALL_MONTH, FALL_DAY]
    .map((part) => String(part).padStart(2, "0"))
    .join("-");
  return [`${start}-${fall}`, `${start + 1}-${fall}`];
}

/** The school years a month has days in: two for July, when fall starts. */
export function schoolYearsOfMonth(month: MonthKey) {
  const first = schoolYear(new Date(`${month}-01T12:00:00Z`));
  const last = schoolYear(new Date(`${month}-28T12:00:00Z`));
  return first === last ? [first] : [first, last];
}

/** School years with a settled event, newest first. Takes events oldest first. */
export function pastSchoolYears(
  events: readonly { startsAt: Date }[],
  now: Date,
) {
  const settled = events.filter((event) => isSettled(event, now));
  return [...new Set(settled.map((e) => schoolYear(e.startsAt)))].reverse();
}

/**
 * The school years with something for /events to list while its grid shows
 * `month`, newest first: `pastSchoolYears`, after those of events over before
 * that month but not yet a day old. These come from `upcoming` (soonest first),
 * which has the reminder flag that `days` lacks.
 */
export function listedSchoolYears(
  upcoming: readonly Pick<SpanEvent, "startsAt" | "reminder">[],
  days: readonly { startsAt: Date }[],
  month: MonthKey,
  now: Date,
) {
  const justEnded = upcoming
    .filter((event) => isArchived(event, month, now))
    .map((event) => schoolYear(event.startsAt))
    .reverse();
  return [...new Set([...justEnded, ...pastSchoolYears(days, now)])];
}

/** `fall-2026` or `spring-2027`. Rolls over on July 25th and January 1st. */
export function semester(now: Date) {
  const today = atlantaParts(now);
  return `${inFall(today) ? "fall" : "spring"}-${today.year}`;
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
