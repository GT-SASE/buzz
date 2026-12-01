import type { DescMethodUnary } from "@bufbuild/protobuf";
import {
  timestampDate,
  timestampFromDate,
  type Timestamp,
} from "@bufbuild/protobuf/wkt";
import type {
  ChapterServiceAttendanceResponse,
  ChapterServiceTurnoutResponse,
} from "@buzz/contract/gen/buzz/v1/chapter_pb";
import {
  EventCadence,
  EventCheckInMethod,
  EventScope,
  type EventCheckInRow,
  type EventDetail,
  type EventListed,
  type EventPeek,
  type EventServiceGetByIdResponse,
  type EventServiceListAllResponse,
  type EventSeries,
  type EventSignup,
  type EventServiceUpcomingResponse,
  type EventUpcoming,
} from "@buzz/contract/gen/buzz/v1/event_pb";
import {
  NoticeChannel,
  type Notice,
} from "@buzz/contract/gen/buzz/v1/notice_pb";
import { Code, ConnectError } from "@connectrpc/connect";
import { createConnectQueryKey } from "@connectrpc/connect-query";
import type { QueryClient } from "@tanstack/react-query";

import type { Notice as LegacyNotice } from "~/app/portal/_lib/notice";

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

/** Connect's own message has a `[code]` prefix; the toast says only the sentence. */
export const errorMessage = (error: unknown, fallback: string): string =>
  error instanceof ConnectError
    ? error.rawMessage
    : error instanceof Error
      ? error.message
      : fallback;

export const isUnauthenticated = (error: unknown): boolean =>
  error instanceof ConnectError && error.code === Code.Unauthenticated;

export const isNotFound = (error: unknown): boolean =>
  error instanceof ConnectError && error.code === Code.NotFound;

/**
 * Marks every cached answer of these methods stale, whatever input it was asked
 * with: the one thing a mutation owes the screens that read what it wrote.
 */
export function invalidate(
  queryClient: QueryClient,
  ...methods: DescMethodUnary[]
): Promise<unknown> {
  return Promise.all(
    methods.map((schema) =>
      queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({ schema, cardinality: undefined }),
      }),
    ),
  );
}

/** The `noticeToast` shape of what an officer's change sent. */
export function legacyNotice(notice: Notice | undefined): LegacyNotice {
  return {
    sent: notice?.sent ?? 0,
    failed: notice?.failed ?? 0,
    skipped: notice?.skipped ?? 0,
    channel:
      notice?.channel === NoticeChannel.POSTED
        ? "posted"
        : notice?.channel === NoticeChannel.FAILED
          ? "failed"
          : "off",
  };
}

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
  };
}
export type UpcomingEvent = ReturnType<typeof upcomingEvent>;

export const upcomingEvents = (answer: EventServiceUpcomingResponse) =>
  answer.events.map(upcomingEvent);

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

/** The chapter's attendance figures. `period` is one of the four the request names. */
export function attendanceFigures(answer: ChapterServiceAttendanceResponse) {
  return {
    period: answer.period,
    since: dateOrNull(answer.since),
    until: dateOf(answer.until),
    events: answer.events,
    checkIns: answer.checkIns,
    uniqueMembers: answer.uniqueMembers,
    averageAttendance: answer.averageAttendance,
    series: answer.series.map((event) => ({
      id: event.id,
      title: event.title,
      startsAt: dateOf(event.startsAt),
      checkIns: event.checkIns,
    })),
  };
}
export type AttendanceFigures = ReturnType<typeof attendanceFigures>;

/** The events chart: past events split by first-timers, and RSVPs for upcoming ones. */
export function turnoutFigures(answer: ChapterServiceTurnoutResponse) {
  return {
    events: answer.events.map((event) => ({
      id: event.id,
      title: event.title,
      startsAt: dateOf(event.startsAt),
      checkIns: event.checkIns,
      firstTimers: event.firstTimers,
      returning: event.returning,
    })),
    upcoming: answer.upcoming.map((event) => ({
      id: event.id,
      title: event.title,
      startsAt: dateOf(event.startsAt),
      rsvps: event.rsvps,
    })),
  };
}
export type TurnoutFigures = ReturnType<typeof turnoutFigures>;
