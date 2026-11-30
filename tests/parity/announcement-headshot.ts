import type { SQL } from "bun";

import type { Case, Who } from "./harness";

/**
 * The parity cases of `announcement` and `headshot`. Queries are `readOnly`, as
 * a shadowed one must be. The harness compares answers (a refused call by its
 * code, and a validation error by the fields it names), and the rows of every
 * table, so `announcement.set` and `headshot.remove` also compare the page row,
 * the audit row and the photo rows they leave.
 *
 * `HeadshotService.Upload` and `RemoveMine` have no procedure to compare: they
 * are what `/api/portal/headshot` stores, and Next still runs that route.
 */

const BANNER = {
  enabled: true,
  message: "Spring kickoff is Thursday.",
  linkLabel: "See the calendar",
  linkHref: "/events",
};

/** The banner as an officer left it. */
async function banner(sql: SQL, published: boolean) {
  await sql`insert into public.buzz_page (slug, title, description, body, published, "createdById")
    values ('site-banner', ${BANNER.message}, ${BANNER.linkLabel}, ${BANNER.linkHref}, ${published}, 'parity-officer')`;
}

/**
 * A published board: the member holds Chair (a pending candidate with more
 * ballots does not count), the officer and the nameless member are tied for
 * Treasurer, and nobody voted for Secretary. The member has a photo when asked.
 */
async function board(sql: SQL, photo = false) {
  await sql`insert into public.buzz_election (id, year, title, phase)
    values ('parity-e1', '2999-3000', 'Parity board', 'published')`;
  await sql`insert into public.buzz_election_position (id, "electionId", title, "sortOrder")
    values ('parity-chair', 'parity-e1', 'Chair', 0),
           ('parity-treasurer', 'parity-e1', 'Treasurer', 1),
           ('parity-secretary', 'parity-e1', 'Secretary', 2)`;
  await sql`insert into public.buzz_election_candidate (id, "positionId", "userId", statement, status)
    values ('parity-c1', 'parity-chair', 'parity-member', 'me', 'approved'),
           ('parity-c2', 'parity-treasurer', 'parity-officer', 'me', 'approved'),
           ('parity-c3', 'parity-treasurer', 'parity-nameless', 'me', 'approved'),
           ('parity-c4', 'parity-chair', 'parity-superAdmin', 'me', 'pending')`;
  await sql`insert into public.buzz_election_ballot ("positionId", "candidateId")
    values ('parity-chair', 'parity-c1'),
           ('parity-treasurer', 'parity-c2'),
           ('parity-treasurer', 'parity-c3'),
           ('parity-chair', 'parity-c4'),
           ('parity-chair', 'parity-c4')`;
  if (photo) {
    await sql`insert into public.buzz_board_photo ("userId", "contentType", "byteSize", bytes, etag)
      values ('parity-member', 'image/webp', 3, 'YWJj', ${"a".repeat(32)})`;
  }
}

const query = (
  path: string,
  as: Who,
  name: string,
  more: Partial<Case> = {},
): Case => ({ name: `${path}: ${name}`, path, as, readOnly: true, ...more });

const mutation = (
  path: string,
  as: Who,
  name: string,
  input: unknown,
  more: Partial<Case> = {},
): Case => ({ name: `${path}: ${name}`, path, as, input, ...more });

const set = (name: string, input: unknown, more: Partial<Case> = {}) =>
  mutation("announcement.set", "officer", name, input, more);

export const CASES: Case[] = [
  query("announcement.get", "officer", "no banner saved yet"),
  query("announcement.get", "officer", "a saved banner", {
    seed: (sql) => banner(sql, true),
  }),
  query("announcement.get", "officer", "switched off, the text kept", {
    seed: (sql) => banner(sql, false),
  }),
  query("announcement.get", "member", "a member is refused"),
  query("announcement.get", "anonymous", "no session is refused"),

  set("saves a banner", { ...BANNER, message: `  ${BANNER.message}  ` }),
  set(
    "saves over the banner that is there",
    {
      ...BANNER,
      enabled: false,
      message: "Kickoff moved to Friday.",
      linkLabel: "",
      linkHref: "",
    },
    { seed: (sql) => banner(sql, true) },
  ),
  set("an https link", { ...BANNER, linkHref: "https://example.com/a?b=1" }),
  set("an empty message", { ...BANNER, message: "   " }),
  set("a message over the limit", { ...BANNER, message: "x".repeat(201) }),
  set("a label over the limit", { ...BANNER, linkLabel: "x".repeat(41) }),
  set("an address over the limit", {
    ...BANNER,
    linkHref: `/${"x".repeat(500)}`,
  }),
  // zod 4 counts a string's limits in code points: an emoji is 1, though
  // JavaScript's `.length` says 2.
  set("a message of 200 emoji", { ...BANNER, message: "🚀".repeat(200) }),
  set("a message of 201 emoji is over the limit", {
    ...BANNER,
    message: "🚀".repeat(201),
  }),
  set("a label of 40 emoji", { ...BANNER, linkLabel: "🚀".repeat(40) }),
  set("a label of 41 emoji is over the limit", {
    ...BANNER,
    linkLabel: "🚀".repeat(41),
  }),
  set("an address of 500 emoji", {
    ...BANNER,
    linkHref: `/${"🚀".repeat(499)}`,
  }),
  set("an address of 501 emoji is over the limit", {
    ...BANNER,
    linkHref: `/${"🚀".repeat(500)}`,
  }),
  set("a label without an address", { ...BANNER, linkHref: "" }),
  set("an address without a label", { ...BANNER, linkLabel: "" }),
  set("a javascript: address", { ...BANNER, linkHref: "javascript:alert(1)" }),
  set("a protocol-relative address", {
    ...BANNER,
    linkHref: "//evil.example/x",
  }),
  set("a plain http address", { ...BANNER, linkHref: "http://example.com" }),
  set("a backslash after the slash", {
    ...BANNER,
    linkHref: "/\\evil.example",
  }),
  set("an address with a space", { ...BANNER, linkHref: "/events now" }),
  set("a malformed https address", { ...BANNER, linkHref: "https://" }),
  set("every problem at once", {
    enabled: true,
    message: "",
    linkLabel: "x".repeat(41),
    linkHref: "http://example.com",
  }),
  mutation("announcement.set", "member", "a member is refused", BANNER),
  mutation("announcement.set", "anonymous", "no session is refused", BANNER),

  query("headshot.mine", "member", "a seat holder with a photo", {
    seed: (sql) => board(sql, true),
  }),
  query("headshot.mine", "member", "a seat holder with no photo", {
    seed: (sql) => board(sql),
  }),
  query("headshot.mine", "officer", "a seat shared by a tie", {
    seed: (sql) => board(sql, true),
  }),
  query("headshot.mine", "nameless", "a holder with no name", {
    seed: (sql) => board(sql),
  }),
  query("headshot.mine", "superAdmin", "a pending candidate holds no seat", {
    seed: (sql) => board(sql, true),
  }),
  query("headshot.mine", "member", "no election published"),
  query("headshot.mine", "anonymous", "no session is refused"),

  query("headshot.seats", "officer", "the board, open seats left out", {
    seed: (sql) => board(sql, true),
  }),
  query("headshot.seats", "officer", "no election published"),
  query("headshot.seats", "member", "a member is refused", {
    seed: (sql) => board(sql),
  }),
  query("headshot.seats", "anonymous", "no session is refused"),

  mutation(
    "headshot.remove",
    "officer",
    "takes a photo down",
    { userId: "parity-member" },
    {
      seed: (sql) => board(sql, true),
    },
  ),
  mutation(
    "headshot.remove",
    "officer",
    "a member with no photo",
    { userId: "parity-member" },
    {
      seed: (sql) => board(sql),
    },
  ),
  mutation("headshot.remove", "officer", "an unknown member", {
    userId: "nobody",
  }),
  mutation("headshot.remove", "officer", "no id", { userId: "" }),
  mutation(
    "headshot.remove",
    "member",
    "a member is refused",
    { userId: "parity-member" },
    {
      seed: (sql) => board(sql, true),
    },
  ),
  mutation("headshot.remove", "anonymous", "no session is refused", {
    userId: "parity-member",
  }),
];
