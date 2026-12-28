import {
  timestampDate,
  timestampFromDate,
  type Timestamp,
} from "@bufbuild/protobuf/wkt";
import {
  EventCadence,
  EventCheckInMethod,
  EventScope,
  type EventCheckInRow,
  type EventDetail,
  type EventListed,
  type EventPeek,
  type EventServiceFeedbackResponse,
  type EventServiceGetByIdResponse,
  type EventServiceHomeResponse,
  type EventServiceListAllResponse,
  type EventServicePendingFeedbackResponse,
  type EventSeries,
  type EventSignup,
  type EventServiceUpcomingResponse,
  type EventUpcoming,
} from "@buzz/contract/gen/buzz/v1/event_pb";

/**
 * The event and election pages read Go's messages through these helpers, which
 * give a component the plain shapes it was written against: a `Timestamp` is a
 * `Date`, an unset field is `null`, an enum is the lowercase word the tRPC
 * procedures returned. They are the `select` of a `useQuery`, and the one place
 * a message's own shape (a 64-bit `seconds`, a `$typeName`) is known.
 */

/** An unset time is `null`. */
export function dateOrNull(value: Timestamp | undefined): Date | null {
  return value ? timestampDate(value) : null;
}

/**
 * A time the message always carries. If one is somehow missing it is an invalid
 * Date, which the portal's formatters print as a dash rather than as 1970.
 */
export function dateOf(value: Timestamp | undefined): Date {
  return value ? timestampDate(value) : new Date(Number.NaN);
}

/**
 * A request's time, or unset for a missing or invalid date: Go then answers
 * with its own "required" sentence, and nothing throws in a form handler.
 */
export function timestampOrUnset(
  value: Date | null | undefined,
): Timestamp | undefined {
  return value && !Number.isNaN(value.getTime())
    ? timestampFromDate(value)
    : undefined;
}

const orNull = <T>(value: T | undefined): T | null => value ?? null;

export type Cadence = "weekly" | "biweekly";
export type Scope = "one" | "future";
export type CheckInMethod = "code" | "manual";

const cadences: Partial<Record<EventCadence, Cadence>> = {
  [EventCadence.WEEKLY]: "weekly",
  [EventCadence.BIWEEKLY]: "biweekly",
};

export const cadenceEnum = (cadence: Cadence): EventCadence =>
  cadence === "biweekly" ? EventCadence.BIWEEKLY : EventCadence.WEEKLY;

export const scopeEnum = (scope: Scope): EventScope =>
  scope === "future" ? EventScope.FUTURE : EventScope.ONE;

const series = (value: EventSeries | undefined) =>
  value
    ? {
        seriesId: value.seriesId,
        cadence: cadences[value.cadence] ?? "weekly",
        position: value.position,
      }
    : null;

const method = (value: EventCheckInMethod): CheckInMethod =>
  value === EventCheckInMethod.MANUAL ? "manual" : "code";

/** One row of an officer's list. */
export function listedEvent(event: EventListed) {
  return {
    id: event.id,
    title: event.title,
    description: orNull(event.description),
    location: orNull(event.location),
    startsAt: dateOf(event.startsAt),
    pointsValue: event.pointsValue,
    checkInEnabled: event.checkInEnabled,
    maxCheckIns: orNull(event.maxCheckIns),
    archivedAt: dateOrNull(event.archivedAt),
    attendees: event.attendees,
    series: series(event.series),
    isPast: event.isPast,
    notYetOpen: event.notYetOpen,
    opensAt: dateOf(event.opensAt),
  };
}
export type ListedEvent = ReturnType<typeof listedEvent>;

const detail = (event: EventDetail | undefined) => {
  if (!event) throw new Error("The answer has no event.");
  return {
    id: event.id,
    title: event.title,
    description: orNull(event.description),
    location: orNull(event.location),
    startsAt: dateOf(event.startsAt),
    pointsValue: event.pointsValue,
    checkInEnabled: event.checkInEnabled,
    maxCheckIns: orNull(event.maxCheckIns),
    currentCheckIns: event.currentCheckIns,
    archivedAt: dateOrNull(event.archivedAt),
  };
};

const rosterRow = (row: EventCheckInRow) => ({
  userId: row.userId,
  name: orNull(row.name),
  email: row.email,
  method: method(row.method),
  pointsEarned: row.pointsEarned,
  checkedInAt: dateOf(row.checkedInAt),
});
export type RosterRow = ReturnType<typeof rosterRow>;

const signup = (row: EventSignup) => ({
  userId: row.userId,
  name: orNull(row.name),
  email: row.email,
  createdAt: dateOf(row.createdAt),
});

/** An event with its door list, RSVPs and waitlist, as an officer's screen reads it. */
export function eventDetail(answer: EventServiceGetByIdResponse) {
  return {
    event: detail(answer.event),
    series: series(answer.series),
    waitlist: answer.waitlist.map(signup),
    roster: answer.roster.map(rosterRow),
    rosterTotal: answer.rosterTotal,
    isPast: answer.isPast,
    notYetOpen: answer.notYetOpen,
    opensAt: dateOf(answer.opensAt),
    rsvps: answer.rsvps.map(signup),
  };
}

/**
 * The door cannot fill: the event is archived, has check-in switched off, is
 * past, or came with no event at all. Not the same as "not open yet", which
 * opens by itself. It takes the raw answer, so a `refetchInterval` can read it
 * from `query.state.data`, where a `select` has not run. The officer's roster
 * stops polling by it and the projector slows down by it.
 */
export function doorIsShut(answer: EventServiceGetByIdResponse) {
  const { event } = answer;
  return (
    !event ||
    event.archivedAt !== undefined ||
    !event.checkInEnabled ||
    answer.isPast
  );
}

/**
 * What the projector asks `getById` for: one door-list row, the fewest the
 * contract allows. The wall shows `rosterTotal`, which counts every check-in
 * whatever the page size, so the other ninety-nine names and emails the default
 * page carries would cross the wire every poll for nothing. The server render
 * and the browser hook both take their input from here, so their query keys
 * match and the hydrated answer is the one the hook finds.
 */
export const projectorInput = (id: string) => ({ id, limit: 1 });

/**
 * What the officer's attendance screen asks `getById` for: the longest door
 * list the contract allows. The server render and the browser hook share it, as
 * with `projectorInput`.
 */
export const rosterInput = (id: string) => ({ id, limit: 500 });

/** The officer's event list, newest start first. */
export const listedEvents = (answer: EventServiceListAllResponse) => ({
  events: answer.events.map(listedEvent),
  total: answer.total,
});

/** What the officer's event form holds, as `create` and `update` take it. */
export type EventFields = {
  title: string;
  startsAt: Date;
  pointsValue: number;
  location: string | undefined;
  description: string | undefined;
  maxCheckIns: number | null;
};

export const eventFields = (fields: EventFields) => ({
  title: fields.title,
  startsAt: timestampOrUnset(fields.startsAt),
  pointsValue: fields.pointsValue,
  location: fields.location,
  description: fields.description,
  maxCheckIns: fields.maxCheckIns ?? undefined,
});

/** The attendance export, newest check-in first. */
export const exportRows = (rows: EventCheckInRow[]) => rows.map(rosterRow);

/** One event of the member's upcoming list. */
export function upcomingEvent(event: EventUpcoming) {
  return {
    id: event.id,
    title: event.title,
    description: orNull(event.description),
    location: orNull(event.location),
    startsAt: dateOf(event.startsAt),
    pointsValue: event.pointsValue,
    checkInEnabled: event.checkInEnabled,
    maxCheckIns: orNull(event.maxCheckIns),
    attendedAt: dateOrNull(event.attendedAt),
    rsvpedAt: dateOrNull(event.rsvpedAt),
    seatsLeft: orNull(event.seatsLeft),
    waitlistPosition: orNull(event.waitlistPosition),
    full: event.full,
    rsvpOpen: event.rsvpOpen,
    checkInOpen: event.checkInOpen,
    reminder: event.reminder,
  };
}
export type UpcomingEvent = ReturnType<typeof upcomingEvent>;

export const upcomingEvents = (answer: EventServiceUpcomingResponse) =>
  answer.events.map(upcomingEvent);

/** The newest event the member can still rate, or null. */
export function eventToRate(answer: EventServicePendingFeedbackResponse) {
  const event = answer.events[0];
  return event ? { id: event.id, title: event.title } : null;
}

/** An event's answers added up. `average` is null until enough have answered. */
export const eventFeedback = (answer: EventServiceFeedbackResponse) => ({
  count: answer.count,
  average: orNull(answer.average),
  ratings: answer.ratings,
  comments: answer.comments,
});

/** What the check-in confirm screen names, or null for a code that admits to nothing. */
export function peekedEvent(answer: { event?: EventPeek }) {
  const event = answer.event;
  return event
    ? {
        title: event.title,
        startsAt: dateOf(event.startsAt),
        location: orNull(event.location),
        pointsValue: event.pointsValue,
        checkInOpen: event.checkInOpen,
      }
    : null;
}

/**
 * What the member's card page reads in one call: their totals, the events they
 * attended, newest first, and the ones still open to them.
 */
export function homeEvents(answer: EventServiceHomeResponse) {
  const stats = answer.stats;
  return {
    stats: {
      totalEvents: stats?.totalEvents ?? 0,
      totalPoints: stats?.totalPoints ?? 0,
      memberSince: dateOrNull(stats?.memberSince),
      semester: {
        totalPoints: stats?.semester?.totalPoints ?? 0,
        totalEvents: stats?.semester?.totalEvents ?? 0,
      },
    },
    attended: answer.attended.map((event) => ({
      id: event.id,
      title: event.title,
      location: orNull(event.location),
      startsAt: dateOf(event.startsAt),
      pointsEarned: event.pointsEarned,
      method: method(event.method),
    })),
    upcoming: answer.upcoming.map((event) => ({
      id: event.id,
      title: event.title,
      location: orNull(event.location),
      startsAt: dateOf(event.startsAt),
      pointsValue: event.pointsValue,
      checkInOpen: event.checkInOpen,
      attendedAt: dateOrNull(event.attendedAt),
    })),
  };
}
