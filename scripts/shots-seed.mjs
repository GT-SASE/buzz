// Throwaway, shots/portal branch only: fills an empty, migrated scratch database
// with invented people so scripts/shots.mjs can look at the signed-in portal.
// The two sessions it inserts are the only way in; no application code changes.
import { SQL } from "bun";

import { semester, schoolYear } from "../sites/web/src/lib/terms.ts";
import { guardTestDatabase } from "../tests/setup/guard.ts";

const guard = guardTestDatabase(process.env);
if (!guard.ok) throw new Error(guard.reason);

const HOUR = 3_600_000;
const DAY = 24 * HOUR;
const now = new Date();
const term = semester(now);
const year = schoolYear(now);
const [season, calendarYear] = term.split("-");
// The first day of this semester, so "this semester" stays true whenever it runs.
const termStart = Date.parse(
  `${calendarYear}-${season === "fall" ? "07-26" : "01-02"}T17:00:00Z`,
);
const inTerm = (fraction) =>
  new Date(termStart + (now.getTime() - 2 * DAY - termStart) * fraction);
const ahead = (days, hour = 23) => {
  const when = new Date(now.getTime() + days * DAY);
  when.setUTCHours(hour, 0, 0, 0);
  return when;
};

const names = [
  "Priya Raman",
  "Marcus Chen",
  "Aiko Tanaka",
  "Devon Brooks",
  "Linh Pham",
  "Omar Haddad",
  "Sofia Marquez",
  "Ethan Park",
  "Nadia Okoye",
  "Ravi Iyer",
  "Grace Liu",
  "Jonah Feld",
  "Mei Watanabe",
  "Carlos Ibarra",
  "Hannah Sato",
  "Kwame Mensah",
  "Anjali Deshmukh",
  "Tyler Nguyen",
  "Isabel Fontaine",
  "Yusuf Demir",
  "Chloe Zhang",
  "Diego Alvarado",
  "Fatima Noor",
  "Bartholomew Vanderschoot-Ramanathan",
  "Sean Kim",
  "Lucia Ferraro",
  "Arjun Mehta",
];
const roleOf = (index) => {
  if (index === 1) return "SUPER_ADMIN";
  return index === 2 || index === 3 ? "ADMIN" : "MEMBER";
};
const people = names.map((name, index) => ({
  id: `shots-user-${index}`,
  name,
  email: `${name.toLowerCase().replace(/[^a-z]+/g, ".")}@example.com`,
  role: roleOf(index),
}));
const [member, officer] = people;

// checkIns, rsvps and waitlist are indexes into `people`.
const range = (from, to) =>
  Array.from({ length: to - from }, (_, i) => from + i);
const events = [
  {
    id: "open",
    title: "General Body Meeting: Winter Wrap-up",
    at: new Date(now.getTime() - HOUR / 2),
    location: "Klaus Advanced Computing, room 1456",
    description: "Year in review, officer shout-outs and food.",
    checkIns: range(2, 14),
    capacity: 14,
    rsvps: range(0, 14),
    waitlist: range(14, 17),
  },
  {
    id: "full",
    title: "Resume workshop with alumni recruiters",
    at: ahead(3),
    location: "Student Center Ballroom, second floor",
    description: "Fifteen-minute one-on-one reviews. Bring a printed copy.",
    capacity: 5,
    rsvps: range(2, 7),
    waitlist: range(7, 10),
  },
  {
    id: "rsvped",
    title: "Lunar New Year potluck",
    at: ahead(8),
    location: "Tech Green pavilion",
    description: "Bring a dish to share.",
    capacity: 40,
    rsvps: range(0, 6),
  },
  {
    id: "long",
    title:
      "Professional development panel with engineers from several companies whose names are long",
    at: ahead(15),
    location: "Clough Undergraduate Learning Commons, room 152, east entrance",
    description: "Ask anything about internships. ".repeat(8),
  },
  { id: "bare", title: "Board game social", at: ahead(22) },
  {
    id: "fair",
    title: "Campus career fair",
    at: ahead(30, 14),
    location: "McCamish Pavilion",
    points: 0,
    checkIn: false,
  },
  {
    id: "past1",
    title: "Study night before finals",
    at: ahead(-2),
    location: "Van Leer C457",
    checkIns: [0, 1, ...range(5, 16)],
    rsvps: range(0, 9),
  },
  {
    id: "past5",
    title: "Professional development night with engineers from several companies",
    at: ahead(-5),
    checkIns: range(0, 6),
  },
  {
    id: "past2",
    title: "Mock interview night",
    at: inTerm(0.75),
    location: "Van Leer C457",
    checkIns: range(0, 24),
    rsvps: range(0, 18),
  },
  {
    id: "past3",
    title: "Boba and bonding",
    at: inTerm(0.5),
    location: "Tech Square",
    checkIns: [0, ...range(8, 20)],
    rsvps: range(0, 15),
  },
  {
    id: "past4",
    title: "Fall welcome cookout",
    at: inTerm(0.2),
    location: "Tech Green",
    checkIns: [0, 1, ...range(3, 27)],
    rsvps: range(0, 20),
  },
  {
    id: "archived",
    title: "Cancelled kayaking trip",
    at: inTerm(0.4),
    archived: true,
  },
  {
    id: "old1",
    title: "Spring banquet",
    at: new Date(termStart - 40 * DAY),
    location: "Exhibition Hall",
    checkIns: range(0, 18),
  },
  {
    id: "old2",
    title: "Alumni panel",
    at: new Date(termStart - 90 * DAY),
    location: "Clough 152",
    checkIns: [0, ...range(10, 22)],
  },
  {
    id: "old3",
    title: "Hack night",
    at: new Date(termStart - 300 * DAY),
    checkIns: [1, ...range(3, 12)],
    archived: true,
  },
];

const state = {
  sessions: { member: crypto.randomUUID(), officer: crypto.randomUUID() },
  memberId: member.id,
  eventId: "shots-event-past2",
  openEventId: "shots-event-open",
  applicationId: "shots-app-0",
  pageId: "shots-page-handbook",
};

const sql = new SQL(process.env.TEST_DATABASE_URL);
await sql.begin(async (tx) => {
  for (const p of people) {
    await tx`insert into buzz_user (id, name, email, role, "emailVerified")
      values (${p.id}, ${p.name}, ${p.email}, ${p.role}, ${new Date(now.getTime() - 400 * DAY)})`;
  }
  for (const [who, person] of [
    ["member", member],
    ["officer", officer],
  ]) {
    await tx`insert into buzz_session ("sessionToken", "userId", expires)
      values (${state.sessions[who]}, ${person.id}, ${new Date(now.getTime() + 7 * DAY)})`;
  }
  for (const [i, p] of people.entries()) {
    await tx`insert into buzz_member_profile ("userId", "graduationYear") values (${p.id}, ${2027 + (i % 4)})`;
  }
  await tx`insert into buzz_leaderboard_preference ("userId", "hideName") values (${people[9].id}, true)`;

  for (const [n, e] of events.entries()) {
    const id = `shots-event-${e.id}`;
    const points = e.points ?? 10;
    const checkIns = e.checkIns ?? [];
    await tx`insert into buzz_event (id, title, description, location, "startsAt", "pointsValue", "checkInCode", "checkInEnabled", "maxCheckIns", "currentCheckIns", "archivedAt", "createdById", "createdAt")
      values (${id}, ${e.title}, ${e.description ?? null}, ${e.location ?? null}, ${e.at}, ${points}, ${"Shots" + String(n).padStart(7, "0")}, ${e.checkIn ?? true}, ${e.capacity ?? null}, ${checkIns.length}, ${e.archived ? now : null}, ${officer.id}, ${new Date(e.at.getTime() - 14 * DAY)})`;
    for (const [k, i] of checkIns.entries()) {
      const at = new Date(Math.min(e.at.getTime() + k * 60_000, now.getTime()));
      const manual = k % 9 === 1;
      await tx`insert into buzz_event_check_in ("eventId", "userId", method, "pointsEarned", "actedByUserId", "checkedInAt")
        values (${id}, ${people[i].id}, ${manual ? "manual" : "code"}, ${points}, ${manual ? officer.id : null}, ${at})`;
      await tx`insert into buzz_points_ledger ("userId", delta, reason, source, "eventId", at)
        values (${people[i].id}, ${points}, ${e.title}, ${manual ? "manual_check_in" : "check_in"}, ${id}, ${at})`;
    }
    for (const i of e.rsvps ?? []) {
      await tx`insert into buzz_event_rsvp ("eventId", "userId", "createdAt")
        values (${id}, ${people[i].id}, ${new Date(now.getTime() - 2 * DAY + i * 60_000)})`;
    }
    for (const i of e.waitlist ?? []) {
      await tx`insert into buzz_event_waitlist ("eventId", "userId", "createdAt")
        values (${id}, ${people[i].id}, ${new Date(now.getTime() - DAY + i * 60_000)})`;
    }
  }

  const groups = [
    ["Dumplings", "Food runs and study halls.", 8],
    ["Night Owls", "Late-night project sessions.", 8],
    ["Trailblazers", "Weekend hikes around Atlanta.", 4],
  ];
  for (const [g, [name, description, capacity]] of groups.entries()) {
    await tx`insert into buzz_kin_group (id, year, semester, name, description, capacity)
      values (${`shots-kin-${g}`}, ${year}, ${term}, ${name}, ${description}, ${capacity})`;
  }
  for (const i of range(0, 18)) {
    const enrolled = i < 14;
    await tx`insert into buzz_mentorship_enrollment ("userId", year, role, status, note, points, "enrolledAt")
      values (${people[i].id}, ${year}, ${i % 4 === 1 ? "mentor" : "mentee"}, ${enrolled ? "enrolled" : "interested"}, ${i % 3 === 0 ? "Happy to meet on weekday evenings." : null}, ${enrolled ? 5 * (i % 7) : 0}, ${enrolled ? new Date(termStart + 10 * DAY) : null})`;
    if (enrolled) {
      await tx`insert into buzz_kin_membership ("userId", semester, "groupId", points)
        values (${people[i].id}, ${term}, ${`shots-kin-${i % 3}`}, ${5 * (i % 7)})`;
    }
  }

  await tx`insert into buzz_committee_cycle (id, "closesAt", "createdAt", "createdById")
    values (${term}, ${ahead(21)}, ${new Date(now.getTime() - 5 * DAY)}, ${officer.id})`;
  const statuses = [
    "interviewing",
    "submitted",
    "submitted",
    "accepted",
    "declined",
    "withdrawn",
    "submitted",
    "interviewing",
  ];
  for (const [n, status] of statuses.entries()) {
    const i = n === 0 ? 0 : n + 8;
    await tx`insert into buzz_committee_application (id, "userId", cycle, "wantsEvents", "wantsMarketing", "wantsWebsite", "discordHandle", "eventsWhy", "marketingWhy", "websiteWhy", status, "officerNotes")
      values (${`shots-app-${n}`}, ${people[i].id}, ${term}, true, ${n % 2 === 0}, ${n % 3 === 0}, ${`invented_${n}`}, ${"I enjoyed the socials this semester and want to help run them. ".repeat(3)}, ${n % 2 === 0 ? "I make posters." : null}, ${n % 3 === 0 ? "I know a little React." : null}, ${status}, ${n === 0 ? "Schedule for next week." : null})`;
  }

  await tx`insert into buzz_election (id, year, title, phase, "opensAt", "closesAt", "rollFrozenAt", "createdById")
    values ('shots-election', ${year}, 'Executive board election', 'voting', ${new Date(now.getTime() - DAY)}, ${ahead(5)}, ${new Date(now.getTime() - DAY)}, ${officer.id})`;
  const seats = [
    ["President", 1, [2, 3]],
    ["Internal Vice President", 1, [4, 6]],
    ["Events Director", 3, [7, 8, 10, 11, 23]],
    ["Historian", 1, []],
  ];
  let c = 0;
  for (const [order, [title, count, candidates]] of seats.entries()) {
    const position = `shots-position-${order}`;
    await tx`insert into buzz_election_position (id, "electionId", title, "sortOrder", seats)
      values (${position}, 'shots-election', ${title}, ${order}, ${count})`;
    for (const i of candidates) {
      await tx`insert into buzz_election_candidate (id, "positionId", "userId", statement, status)
        values (${`shots-candidate-${c++}`}, ${position}, ${people[i].id}, 'I would like to serve the chapter and keep events welcoming.', ${i === 6 ? "pending" : "approved"})`;
    }
  }
  for (const p of people) {
    await tx`insert into buzz_election_roll ("electionId", "userId") values ('shots-election', ${p.id})`;
  }

  const pdf = Buffer.from("%PDF-1.4\n%%EOF\n");
  await tx`insert into buzz_resume ("userId", "fileName", "mimeType", "byteSize", "fileBytes")
    values (${member.id}, 'priya-raman-resume.pdf', 'application/pdf', ${pdf.length}, ${pdf.toString("base64")})`;

  const pages = [
    [
      "banner",
      "site-banner",
      "Spring kickoff is open to everyone",
      "See the calendar",
      "/events",
      true,
    ],
    [
      "handbook",
      "handbook",
      "Chapter handbook",
      "How the chapter runs.",
      "# Handbook\n\nCheck in at the door.\n\n- Meetings\n- Socials",
      true,
    ],
    [
      "travel",
      "travel-guide",
      "National conference travel guide",
      "",
      "Draft notes.",
      false,
    ],
  ];
  for (const [key, slug, title, description, body, published] of pages) {
    const id = `shots-page-${key}`;
    await tx`insert into buzz_page (id, slug, title, description, body, published, "createdById")
      values (${id}, ${slug}, ${title}, ${description}, ${body}, ${published}, ${officer.id})`;
    await tx`insert into buzz_page_version ("pageId", number, slug, title, description, body, "createdById", "publishedAt")
      values (${id}, 1, ${slug}, ${title}, ${description}, ${body}, ${officer.id}, ${published ? now : null})`;
  }

  const said = ["Loved the officer awards.", "More vegetarian food next time, please.", null, "The room was full by six and people stood at the back for the whole meeting, so a bigger one would help.", null];
  for (const [i, comment] of said.entries())
    await tx`insert into buzz_event_feedback ("eventId", "userId", rating, comment)
      values ('shots-event-open', ${people[i + 2].id}, ${5 - (i % 3)}, ${comment})`;

  const audit = [
    ["event.create", "event", "shots-event-full", events[1].title],
    ["member.set_role", "member", people[2].id, people[2].name],
    ["election.set_phase", "election", "shots-election", "Executive board"],
    ["event.archive", "event", "shots-event-archived", "Kayaking trip"],
    ["event.manual_check_in", "event", "shots-event-past2", "Mock interviews"],
  ];
  for (const [n, [action, type, id, label]] of audit.entries()) {
    await tx`insert into buzz_audit_log ("actorId", action, "targetType", "targetId", "targetLabel", at)
      values (${officer.id}, ${action}, ${type}, ${id}, ${label}, ${new Date(now.getTime() - n * 7 * HOUR)})`;
  }
});
await sql.close();
await Bun.write(
  `${process.env.RUNNER_TEMP}/shots-state.json`,
  JSON.stringify(state),
);
console.log(`seeded ${people.length} people and ${events.length} events`);
