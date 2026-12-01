import {
  MentorshipRole,
  MentorshipStatus,
  type MentorshipSeat,
  type MentorshipServiceGroupsResponse,
  type MentorshipServiceListResponse,
  type MentorshipServiceMineResponse,
  type MentorshipServiceMyGroupResponse,
  type MentorshipServiceSemestersResponse,
} from "@buzz/contract/gen/buzz/v1/mentorship_pb";

import { enumMap } from "./common-b";

export const mentorshipRole = enumMap([
  [MentorshipRole.MENTOR, "mentor"],
  [MentorshipRole.MENTEE, "mentee"],
] as const);

export const mentorshipStatus = enumMap([
  [MentorshipStatus.INTERESTED, "interested"],
  [MentorshipStatus.ENROLLED, "enrolled"],
  [MentorshipStatus.WITHDRAWN, "withdrawn"],
] as const);

function toSeat(m: MentorshipSeat) {
  return {
    role: mentorshipRole.name(m.role),
    status: mentorshipStatus.name(m.status),
    note: m.note ?? null,
    points: m.points,
    groupId: m.groupId ?? null,
  };
}
export type Seat = ReturnType<typeof toSeat>;

/** The member's signup for this school year, `null` before they have one. */
export function toMine(m: MentorshipServiceMineResponse): Seat | null {
  return m.signup ? toSeat(m.signup) : null;
}

export function toGroups(m: MentorshipServiceGroupsResponse) {
  return m.groups.map((group) => ({
    id: group.id,
    name: group.name,
    description: group.description ?? null,
    capacity: group.capacity ?? null,
    isOpen: group.isOpen,
    memberCount: group.memberCount,
    points: group.points,
    mentors: group.mentors,
  }));
}
export type Group = ReturnType<typeof toGroups>[number];

/** The caller's own group with its roster, `null` when they are in none. */
export function toMyGroup(m: MentorshipServiceMyGroupResponse) {
  if (!m.group) return null;
  return {
    id: m.group.id,
    name: m.group.name,
    description: m.group.description ?? null,
    members: m.group.members.map((member) => ({
      userId: member.userId,
      role: mentorshipRole.name(member.role),
      points: member.points,
      name: member.name ?? null,
      email: member.email,
    })),
  };
}

export function toRoster(m: MentorshipServiceListResponse) {
  return m.rows.map((row) => ({
    userId: row.userId,
    role: mentorshipRole.name(row.role),
    status: mentorshipStatus.name(row.status),
    note: row.note ?? null,
    points: row.points,
    name: row.name ?? null,
    email: row.email,
    groupId: row.groupId ?? null,
  }));
}
export type RosterRow = ReturnType<typeof toRoster>[number];

export function toSemesters(m: MentorshipServiceSemestersResponse) {
  return m.semesters;
}
