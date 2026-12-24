import { timestampDate, type Timestamp } from "@bufbuild/protobuf/wkt";

import type { UserRole } from "@buzz/auth/roles";

import type {
  ChapterServiceOverviewResponse,
  ChapterServiceTurnoutResponse,
} from "@buzz/contract/gen/buzz/v1/chapter_pb";
import {
  LeaderboardPeriod,
  RosterSort,
  type MemberServiceByIdResponse,
  type MemberServiceGraduationYearsResponse,
  type MemberServiceHandoverResponse,
  type MemberServiceLeaderboardResponse,
  type MemberServiceListResponse,
  type RosterMember,
} from "@buzz/contract/gen/buzz/v1/member_pb";
import { Role } from "@buzz/contract/gen/buzz/v1/role_pb";

/**
 * What the portal's components read, built from what Go answers. The tRPC
 * procedures answered a `Date` for an instant, `null` for a missing value, and
 * `"ADMIN"` for `ROLE_ADMIN`, and the components still want those; each helper
 * here is the one place a message becomes that, so a component never reads a
 * `Timestamp` or an enum number. `select` takes these as they are: they are
 * pure and have no state, so a hook that names one keeps its result between
 * renders.
 *
 * Pair a `select` with `placeholderData: keepPreviousData`, never an inline
 * `(previous) => previous`. A placeholder function that is new on each render
 * makes the observer select again each time, a result that holds `Date`s is
 * never equal to the last one, and the hook then renders without end.
 */

/** An instant a message always carries. A missing one is an invalid Date, which `formatDate` shows as a dash. */
export function instant(value: Timestamp | undefined): Date {
  return value ? timestampDate(value) : new Date(Number.NaN);
}

/** An instant a message may leave out. */
export function maybeInstant(value: Timestamp | undefined): Date | null {
  return value ? timestampDate(value) : null;
}

/** `ROLE_ADMIN` as the portal's `"ADMIN"`. Unspecified, which Go never sends, reads as the least access. */
export function roleName(role: Role): UserRole {
  switch (role) {
    case Role.SUPER_ADMIN:
      return "SUPER_ADMIN";
    case Role.ADMIN:
      return "ADMIN";
    default:
      return "MEMBER";
  }
}

export function roleValue(role: UserRole): Role {
  switch (role) {
    case "SUPER_ADMIN":
      return Role.SUPER_ADMIN;
    case "ADMIN":
      return Role.ADMIN;
    case "MEMBER":
      return Role.MEMBER;
  }
}

// ------------------------------------------------------------------- resume

export type ResumeView = {
  fileName: string;
  byteSize: number;
  uploadedAt: Date;
};

/** A resume's card (a `ResumeInfo` or a `MemberResume`), or `null` for none. */
export function resumeView(
  info:
    { fileName: string; byteSize: number; uploadedAt?: Timestamp } | undefined,
): ResumeView | null {
  return info
    ? {
        fileName: info.fileName,
        byteSize: info.byteSize,
        uploadedAt: instant(info.uploadedAt),
      }
    : null;
}

// ------------------------------------------------------------------ chapter

export type ChapterOverview = {
  members: { total: number; withCheckIns: number };
  checkIns: { total: number; last30Days: number };
  events: {
    total: number;
    past: number;
    upcoming: number;
    averageAttendance: number;
  };
};

export function chapterOverview(
  message: ChapterServiceOverviewResponse,
): ChapterOverview {
  const { members, checkIns, events } = message;
  return {
    members: {
      total: members?.total ?? 0,
      withCheckIns: members?.withCheckIns ?? 0,
    },
    checkIns: {
      total: checkIns?.total ?? 0,
      last30Days: checkIns?.last30Days ?? 0,
    },
    events: {
      total: events?.total ?? 0,
      past: events?.past ?? 0,
      upcoming: events?.upcoming ?? 0,
      averageAttendance: events?.averageAttendance ?? 0,
    },
  };
}

export type Turnout = {
  events: {
    id: string;
    title: string;
    startsAt: Date;
    checkIns: number;
    firstTimers: number;
    returning: number;
  }[];
  upcoming: { id: string; title: string; startsAt: Date; rsvps: number }[];
};

export function turnout(message: ChapterServiceTurnoutResponse): Turnout {
  return {
    events: message.events.map((row) => ({
      id: row.id,
      title: row.title,
      startsAt: instant(row.startsAt),
      checkIns: row.checkIns,
      firstTimers: row.firstTimers,
      returning: row.returning,
    })),
    upcoming: message.upcoming.map((row) => ({
      id: row.id,
      title: row.title,
      startsAt: instant(row.startsAt),
      rsvps: row.rsvps,
    })),
  };
}

// ------------------------------------------------------------------- roster

export type RosterSortKey = "points" | "name" | "recent";

export const rosterSort = {
  points: RosterSort.POINTS,
  name: RosterSort.NAME,
  recent: RosterSort.RECENT,
} as const satisfies Record<RosterSortKey, RosterSort>;

export type RosterRow = {
  id: string;
  name: string | null;
  email: string;
  role: UserRole;
  totalPoints: number;
  totalEvents: number;
  lastCheckInAt: Date | null;
};

export function rosterRow(member: RosterMember): RosterRow {
  return {
    id: member.id,
    name: member.name ?? null,
    email: member.email,
    role: roleName(member.role),
    totalPoints: member.totalPoints,
    totalEvents: member.totalEvents,
    lastCheckInAt: maybeInstant(member.lastCheckInAt),
  };
}

export function roster(message: MemberServiceListResponse) {
  return { members: message.members.map(rosterRow), total: message.total };
}

/** Everyone with access, and the latest winners without it. */
export function handover(message: MemberServiceHandoverResponse) {
  return {
    resultsPublished: message.resultsPublished,
    year: message.year,
    electionTitles: message.electionTitles,
    openSeats: message.openSeats,
    people: message.people.map((person) => ({
      id: person.id,
      name: person.name ?? null,
      email: person.email,
      role: roleName(person.role),
      graduationYear: person.graduationYear ?? null,
      graduationPassed: person.graduationPassed,
      graduatesThisYear: person.graduatesThisYear,
      lastCheckInAt: maybeInstant(person.lastCheckInAt),
      seats: person.seats,
      tiedSeats: person.tiedSeats,
    })),
  };
}

export type HandoverRow = ReturnType<typeof handover>["people"][number];

/** Each listed member's year, by id, for the members who have one. */
export const graduationYears = (
  message: MemberServiceGraduationYearsResponse,
) => message.years;

// ------------------------------------------------------------- member's card

export type MemberDetailView = {
  member: {
    id: string;
    name: string | null;
    email: string;
    role: UserRole;
    image: string | null;
  };
  totalPoints: number;
  totalEvents: number;
  memberSince: Date | null;
  resume: ResumeView | null;
  history: {
    eventId: string;
    title: string;
    startsAt: Date;
    location: string | null;
    pointsEarned: number;
    /** "code" or "manual". */
    method: string;
    checkedInAt: Date;
  }[];
};

export type HistoryRow = MemberDetailView["history"][number];

export function memberDetail(
  message: MemberServiceByIdResponse,
): MemberDetailView {
  const { member, resume } = message;
  return {
    member: {
      id: member?.id ?? "",
      name: member?.name ?? null,
      email: member?.email ?? "",
      role: roleName(member?.role ?? Role.MEMBER),
      image: member?.image ?? null,
    },
    totalPoints: message.totalPoints,
    totalEvents: message.totalEvents,
    memberSince: maybeInstant(message.memberSince),
    resume: resumeView(resume),
    history: message.history.map((row) => ({
      eventId: row.eventId,
      title: row.title,
      startsAt: instant(row.startsAt),
      location: row.location ?? null,
      pointsEarned: row.pointsEarned,
      method: row.method,
      checkedInAt: instant(row.checkedInAt),
    })),
  };
}

// -------------------------------------------------------------- leaderboard

export type LeaderboardPeriodKey = "semester" | "year" | "all";

export const leaderboardPeriod = {
  semester: LeaderboardPeriod.SEMESTER,
  year: LeaderboardPeriod.YEAR,
  all: LeaderboardPeriod.ALL,
} as const satisfies Record<LeaderboardPeriodKey, LeaderboardPeriod>;

export type LeaderboardData = {
  top: {
    rank: number;
    /** `null` for a member who hides their name. */
    name: string | null;
    anonymous: boolean;
    totalPoints: number;
    totalEvents: number;
    isYou: boolean;
  }[];
  /** The caller's own standing, `null` when they are not on the board. */
  you: { rank: number; totalPoints: number; totalEvents: number } | null;
};

export function leaderboardData(
  message: MemberServiceLeaderboardResponse,
): LeaderboardData {
  return {
    top: message.top.map((row) => ({
      rank: row.rank,
      name: row.name ?? null,
      anonymous: row.anonymous,
      totalPoints: row.totalPoints,
      totalEvents: row.totalEvents,
      isYou: row.isYou,
    })),
    you: message.you
      ? {
          rank: message.you.rank,
          totalPoints: message.you.totalPoints,
          totalEvents: message.you.totalEvents,
        }
      : null,
  };
}
