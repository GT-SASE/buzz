import "server-only";

import { unstable_cache } from "next/cache";

import { pool } from "@buzz/auth/db";

import { CHAPTER_ZONE, isReminder, isSettled } from "~/lib/event-time";
import { previousSchoolYear, schoolYear, schoolYearDays } from "~/lib/terms";

export const CHAPTER_EVENTS_TAG = "chapter-events";

/**
 * The public calendar. Every row comes from the same table the officer tools
 * write to. Archived events stay off the site; check-in codes never leave
 * this query.
 */
export type PublicEvent = {
  id: string;
  title: string;
  description: string | null;
  location: string | null;
  startsAt: Date;
  displayDate: string;
  /** Campus-wide listing SASE did not host. Still on /events, not "next up". */
  reminder: boolean;
  /** When an officer last wrote the row. Stable between edits. */
  modifiedAt: Date;
};

type StoredEvent = {
  id: string;
  title: string;
  description: string | null;
  location: string | null;
  startsAt: string;
  displayDate: string;
  reminder: boolean;
  modifiedAt: string;
};

const dayAndTime = new Intl.DateTimeFormat("en-US", {
  month: "short",
  day: "numeric",
  year: "numeric",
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

// checkInCode is deliberately absent. It is a bearer credential, and these are
// the only queries whose output reaches an unauthenticated page.
const COLUMNS = `id, title, description, location, "startsAt", "pointsValue",
  "checkInEnabled", "createdAt", "updatedAt",
  exists (select 1 from buzz_event_check_in c
          where c."eventId" = buzz_event.id) as attended`;

type EventRow = {
  id: string;
  title: string;
  description: string | null;
  location: string | null;
  startsAt: Date;
  pointsValue: number;
  checkInEnabled: boolean;
  attended: boolean;
  createdAt: Date;
  updatedAt: Date | null;
};

function toStored(row: EventRow): StoredEvent {
  const reminder = isReminder(row);
  return {
    id: row.id,
    title: row.title,
    description: row.description,
    location: row.location,
    startsAt: row.startsAt.toISOString(),
    displayDate: (reminder ? dateOnly : dayAndTime).format(row.startsAt),
    reminder,
    modifiedAt: (row.updatedAt ?? row.createdAt).toISOString(),
  };
}

const revive = (row: StoredEvent): PublicEvent => ({
  ...row,
  startsAt: new Date(row.startsAt),
  modifiedAt: new Date(row.modifiedAt),
});

// The first event of each Atlanta day that has one. It answers which months and
// school years have events without loading them. Throws on a database error, as
// every read here does: unstable_cache does not store a throw, so one transient
// failure is not served for the whole revalidate window.
async function fetchEventDays(): Promise<string[]> {
  if (!process.env.DATABASE_URL) return [];
  const { rows } = await pool.query<{ startsAt: Date }>(
    `select min("startsAt") as "startsAt" from buzz_event
     where "archivedAt" is null
     group by ("startsAt" at time zone $1)::date
     order by 1`,
    [CHAPTER_ZONE],
  );
  return rows.map((row) => row.startsAt.toISOString());
}

// One school year at a time, never a row limit: no event drops off the site as
// the years add up, and no cache entry nears Next's 2 MB cap.
async function fetchSchoolYear(year: string): Promise<StoredEvent[]> {
  if (!process.env.DATABASE_URL) return [];
  const [from, until] = schoolYearDays(year);
  const { rows } = await pool.query<EventRow>(
    `select ${COLUMNS} from buzz_event
     where "archivedAt" is null
       and "startsAt" >= ($1::timestamp at time zone $3)
       and "startsAt" < ($2::timestamp at time zone $3)
     order by "startsAt" asc`,
    [from, until, CHAPTER_ZONE],
  );
  return rows.map(toStored);
}

// A missing row is null.
async function fetchChapterEvent(id: string): Promise<StoredEvent | null> {
  if (!process.env.DATABASE_URL) return null;
  const { rows } = await pool.query<EventRow>(
    `select ${COLUMNS} from buzz_event
     where id = $1 and "archivedAt" is null
     limit 1`,
    [id],
  );
  return rows[0] ? toStored(rows[0]) : null;
}

/** Matches the homepage/events ISR in production. `next dev` ignores page
 * `revalidate`, so keep a short data-cache life there. The key carries a
 * version: the data cache outlives a deploy, and a payload read with the
 * wrong shape would break the page until it expired. */
const cacheOptions = {
  tags: [CHAPTER_EVENTS_TAG],
  revalidate: process.env.NODE_ENV === "production" ? 3600 : 60,
};

const loadEventDays = unstable_cache(
  fetchEventDays,
  [CHAPTER_EVENTS_TAG, "days", "v3"],
  cacheOptions,
);

const loadSchoolYear = unstable_cache(
  fetchSchoolYear,
  [CHAPTER_EVENTS_TAG, "year", "v3"],
  cacheOptions,
);

const loadChapterEvent = unstable_cache(
  fetchChapterEvent,
  [CHAPTER_EVENTS_TAG, "event", "v2"],
  cacheOptions,
);

/** The first event of each Atlanta day that has one, soonest first. */
export async function getEventDays() {
  const days = await loadEventDays();
  return days.map((day) => ({ startsAt: new Date(day) }));
}

/** Every event of one school year (`2026-2027`), soonest first. */
export async function getSchoolYearEvents(year: string) {
  return (await loadSchoolYear(year)).map(revive);
}

/**
 * Every event from the school year `since` on, soonest first. With no `since`,
 * all of them.
 */
export async function getEventsSince(since = "") {
  const days = await getEventDays();
  const years = new Set(days.map((day) => schoolYear(day.startsAt)));
  const wanted = [...years].filter((year) => year >= since);
  return (await Promise.all(wanted.map(getSchoolYearEvents))).flat();
}

/**
 * The calendar as it stands: every upcoming event, soonest first, and what has
 * happened since the previous school year began, latest first. Older years are
 * read one at a time. Throws on a database error: a static page that does not
 * render keeps serving its last good copy, instead of publishing an empty
 * calendar over it. (The .ics feed, which an empty answer would turn into every
 * subscriber's calendar losing its events, is the Go backend's.)
 */
export async function getChapterEvents() {
  const now = new Date();
  const events = await getEventsSince(previousSchoolYear(schoolYear(now)));
  return {
    upcoming: events.filter((event) => !isSettled(event, now)),
    past: events.filter((event) => isSettled(event, now)).reverse(),
  };
}

/** Ids are UUIDs; anything that cannot be one never reaches the database. */
const EVENT_ID = /^[A-Za-z0-9_-]{1,255}$/;

/**
 * One public event by id, or null for an unknown id, an archived event, or no
 * database. Past events count: the archive lists them. Throws on a database
 * error rather than answering "not found", so a blip does not become a cached
 * 404.
 */
export async function getChapterEvent(id: string) {
  if (!EVENT_ID.test(id)) return null;
  // The lists are already cached and hold nearly every event anyone links to.
  const { upcoming, past } = await getChapterEvents();
  const listed = [...upcoming, ...past].find((event) => event.id === id);
  if (listed) return listed;
  const row = await loadChapterEvent(id);
  return row ? revive(row) : null;
}
