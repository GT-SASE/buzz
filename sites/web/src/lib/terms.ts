/**
 * Chapter calendar, Atlanta time. A school year runs from July 25th to the
 * next July 25th and holds two semesters: fall (July 25th to December) and
 * spring (January to July 24th). Summer counts as spring so there is never a
 * gap with no current term. The Go service has the same rules
 * (`sites/backend/internal/terms`) for what it stores and counts.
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
  return { year: get("year"), month: get("month"), day: get("day") };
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
