import type { SQL } from "bun";

import { CASES as announcementHeadshot } from "./announcement-headshot";
import { CASES as election } from "./election";
import type { Case, TsCall, Who } from "./harness";
import { CASES as mentorship } from "./mentorship";

/**
 * The parity cases: one or more per procedure in `GO` or `SHADOW`
 * (`tests/api/backend-routing.test.ts` fails when one has none). A case names
 * who calls and what TypeScript answers; the harness asks Go the same thing and
 * compares answers and table rows.
 */

/**
 * TypeScript's `auth.whoami`. It has no procedure, so this is what one would
 * be: the signed-in user as `auth()` makes it, behind the real
 * `protectedProcedure`, with an unset name as `null` like the Go conversion.
 */
async function whoami({ session }: TsCall) {
  const { createCallerFactory, createTRPCRouter, protectedProcedure } =
    await import("../../packages/api/src/trpc");
  const router = createTRPCRouter({
    auth: createTRPCRouter({
      whoami: protectedProcedure.query(({ ctx }) => {
        const { id, email, name, role } = ctx.session.user;
        return { id, email, name: name ?? null, role };
      }),
    }),
  });
  return createCallerFactory(router)({
    session,
    headers: new Headers(),
    db: undefined,
  } as never).auth.whoami();
}

const whoamiAs = (who: Who, name: string): Case => ({
  name: `auth.whoami: ${name}`,
  path: "auth.whoami",
  as: who,
  readOnly: true,
  ts: whoami,
});

// The fixed callers are users "parity-<who>" (see harness.ts).
const MEMBER = "parity-member";

const savedPreferences = (sql: SQL) =>
  sql`insert into public.buzz_notification_preference ("userId", "eventEmails", "electionEmails") values (${MEMBER}, false, true)`;

const savedResume = (sql: SQL) =>
  sql`insert into public.buzz_resume ("userId", "fileName", "mimeType", "byteSize", "fileBytes", "uploadedAt")
      values (${MEMBER}, 'resume.pdf', 'application/pdf', 13, ${Buffer.from("%PDF-1.4 test").toString("base64")}, '2026-09-06T12:00:00Z')`;

/** One case of a procedure the router answers itself, on the default `ts`. */
const call = (path: string, name: string, rest: Partial<Case> = {}): Case => ({
  name: `${path}: ${name}`,
  path,
  as: "member",
  ...rest,
});

const OFFICER = "parity-officer";

type PageSeed = { id: string; slug: string; title: string; at: string };

/** A `buzz_page` row, live or a draft again. */
const pageRow = (sql: SQL, p: PageSeed & { published: boolean }) =>
  sql`insert into public.buzz_page (id, slug, title, description, body, published, "createdById", "createdAt", "updatedAt")
      values (${p.id}, ${p.slug}, ${p.title}, 'About it', 'Body', ${p.published}, ${OFFICER}, ${p.at}::timestamptz, ${p.at}::timestamptz)`;

type VersionSeed = {
  id: string;
  pageId: string;
  number: number;
  slug: string;
  title: string;
  at: string;
  publishedAt?: string;
  supersededAt?: string;
  restoredFrom?: number;
};

const versionRow = (sql: SQL, v: VersionSeed) =>
  sql`insert into public.buzz_page_version (id, "pageId", number, slug, title, description, body, "restoredFrom", "createdById", "createdAt", "updatedAt", "publishedAt", "supersededAt")
      values (${v.id}, ${v.pageId}, ${v.number}, ${v.slug}, ${v.title}, 'About it', 'Body', ${v.restoredFrom ?? null}::int, ${OFFICER}, ${v.at}::timestamptz, ${v.at}::timestamptz, ${v.publishedAt ?? null}::timestamptz, ${v.supersededAt ?? null}::timestamptz)`;

const redirectRow = (sql: SQL, fromSlug: string, pageId: string) =>
  sql`insert into public.buzz_page_redirect ("fromSlug", "pageId", "createdAt") values (${fromSlug}, ${pageId}, '2026-02-02T00:00:00Z')`;

/**
 * Three pages and the banner. `page-a` is live with two published versions and
 * an open draft restored from the first; `page-b` is a page from before the
 * versions table, a draft again; `page-c` is live and its second version was
 * set aside by a restore. `old-kickoff` redirects to `page-a`.
 */
async function seedPages(sql: SQL) {
  await pageRow(sql, {
    id: "page-a",
    slug: "kickoff",
    title: "Kickoff",
    at: "2026-02-01T00:00:00Z",
    published: true,
  });
  await pageRow(sql, {
    id: "page-b",
    slug: "retreat",
    title: "Retreat",
    at: "2026-01-20T00:00:00Z",
    published: false,
  });
  await pageRow(sql, {
    id: "page-c",
    slug: "workshop",
    title: "Workshop",
    at: "2026-02-15T00:00:00Z",
    published: true,
  });
  await pageRow(sql, {
    id: "page-banner",
    slug: "site-banner",
    title: "Banner",
    at: "2026-03-01T00:00:00Z",
    published: true,
  });
  const a = { pageId: "page-a", slug: "kickoff" };
  await versionRow(sql, {
    ...a,
    id: "version-a1",
    number: 1,
    title: "Kickoff",
    at: "2026-01-10T00:00:00Z",
    publishedAt: "2026-01-10T00:00:00Z",
  });
  await versionRow(sql, {
    ...a,
    id: "version-a2",
    number: 2,
    title: "Kickoff",
    at: "2026-02-01T00:00:00Z",
    publishedAt: "2026-02-01T00:00:00Z",
  });
  await versionRow(sql, {
    ...a,
    id: "version-a3",
    number: 3,
    title: "Kickoff draft",
    at: "2026-03-01T00:00:00Z",
    restoredFrom: 1,
  });
  const c = { pageId: "page-c", slug: "workshop", title: "Workshop" };
  await versionRow(sql, {
    ...c,
    id: "version-c1",
    number: 1,
    at: "2026-02-15T00:00:00Z",
    publishedAt: "2026-02-15T00:00:00Z",
  });
  await versionRow(sql, {
    ...c,
    id: "version-c2",
    number: 2,
    at: "2026-02-20T00:00:00Z",
    supersededAt: "2026-02-21T00:00:00Z",
  });
  await redirectRow(sql, "old-kickoff", "page-a");
}

/** `page-a`'s open draft moves to another address. */
const seedMovedDraft = async (sql: SQL) => {
  await seedPages(sql);
  await sql`update public.buzz_page_version set slug = 'kickoff-2026' where id = 'version-a3'`;
};

/** A page taken down after it was live, with no draft open. */
const seedTakenDown = async (sql: SQL) => {
  await seedPages(sql);
  await sql`update public.buzz_page set published = false where id = 'page-c'`;
};

/** A draft whose address has since become a route of the site. */
const seedReservedDraft = async (sql: SQL) => {
  await seedPages(sql);
  await sql`update public.buzz_page_version set slug = 'about' where id = 'version-a3'`;
};

/** A draft whose address another page holds. */
const seedTakenDraft = async (sql: SQL) => {
  await seedPages(sql);
  await sql`update public.buzz_page_version set slug = 'retreat' where id = 'version-a3'`;
};

const draftText = {
  slug: "kickoff",
  title: "  Kickoff, revised ",
  description: " New words ",
  body: "New body",
};

/** The page router's cases: officers only, so a member and a caller with no session are refused. */
function pageCases(): Case[] {
  const officer = (path: string, name: string, rest: Partial<Case> = {}) =>
    call(path, name, { as: "officer", ...rest });
  const seeded = { seed: seedPages };
  const query = { ...seeded, readOnly: true };
  const refused = (path: string, input?: unknown) => [
    call(path, "a member is refused", { input, readOnly: true }),
    call(path, "no session cookie is refused", {
      as: "anonymous",
      input,
      readOnly: true,
    }),
  ];
  return [
    officer("page.list", "no pages", { readOnly: true }),
    officer(
      "page.list",
      "pages with and without drafts, and the banner",
      query,
    ),
    ...refused("page.list"),
    officer("page.byId", "a live page with an open draft", {
      ...query,
      input: { id: "page-a" },
    }),
    officer("page.byId", "a page from before the versions table", {
      ...query,
      input: { id: "page-b" },
    }),
    officer("page.byId", "the banner is not found", {
      ...query,
      input: { id: "page-banner" },
    }),
    officer("page.byId", "an unknown id is not found", {
      ...query,
      input: { id: "nope" },
    }),
    ...refused("page.byId", { id: "page-a" }),
    officer("page.versions", "a live, a published and an open version", {
      ...query,
      input: { id: "page-a" },
    }),
    officer("page.versions", "a version a restore set aside", {
      ...query,
      input: { id: "page-c" },
    }),
    officer("page.versions", "a page with no versions", {
      ...query,
      input: { id: "page-b" },
    }),
    officer("page.versions", "an unknown page has none", {
      ...query,
      input: { id: "nope" },
    }),
    ...refused("page.versions", { id: "page-a" }),

    officer("page.create", "starts a page as a draft", {
      input: {
        slug: "spring-kickoff",
        title: " Spring kickoff ",
        description: " ",
        body: "Hello",
      },
    }),
    officer("page.create", "a slug another page holds is a conflict", {
      ...seeded,
      input: { slug: "kickoff", title: "Kickoff", description: "", body: "" },
    }),
    officer("page.saveDraft", "edits the open draft in place", {
      ...seeded,
      input: { id: "page-a", ...draftText },
    }),
    officer("page.saveDraft", "opens the next version after a publish", {
      ...seeded,
      input: { id: "page-c", ...draftText, slug: "workshop" },
    }),
    officer("page.saveDraft", "a page that was never live follows its draft", {
      ...seeded,
      input: { id: "page-b", ...draftText, slug: "retreat-2026" },
    }),
    officer("page.saveDraft", "a slug another page holds is a conflict", {
      ...seeded,
      input: { id: "page-a", ...draftText, slug: "retreat" },
    }),
    officer("page.saveDraft", "an unknown page is not found", {
      ...seeded,
      input: { id: "nope", ...draftText },
    }),
    officer("page.publish", "publishes the open draft", {
      ...seeded,
      input: { id: "page-a" },
    }),
    officer("page.publish", "a moved slug leaves a redirect", {
      seed: seedMovedDraft,
      input: { id: "page-a" },
    }),
    officer("page.publish", "republishes a page that was taken down", {
      seed: seedTakenDown,
      input: { id: "page-c" },
    }),
    officer("page.publish", "a live page with no draft has nothing new", {
      ...seeded,
      input: { id: "page-c" },
    }),
    officer("page.publish", "a draft at a reserved slug is refused", {
      seed: seedReservedDraft,
      input: { id: "page-a" },
    }),
    officer(
      "page.publish",
      "a draft at a slug another page holds is a conflict",
      {
        seed: seedTakenDraft,
        input: { id: "page-a" },
      },
    ),
    officer("page.unpublish", "takes a live page down", {
      ...seeded,
      input: { id: "page-a" },
    }),
    officer("page.unpublish", "a draft is already a draft", {
      ...seeded,
      input: { id: "page-b" },
    }),
    officer("page.restore", "copies an old version into a new draft", {
      ...seeded,
      input: { id: "page-a", number: 1 },
    }),
    officer("page.restore", "sets an open draft aside", {
      ...seeded,
      input: { id: "page-a", number: 2 },
    }),
    officer("page.restore", "an unknown version is not found", {
      ...seeded,
      input: { id: "page-a", number: 9 },
    }),
    officer("page.delete", "removes the page with its versions and redirects", {
      ...seeded,
      input: { id: "page-a" },
    }),
    officer("page.delete", "an unknown page is not found", {
      ...seeded,
      input: { id: "nope" },
    }),
  ];
}

export const CASES: Case[] = [
  whoamiAs("member", "a member"),
  whoamiAs("officer", "an officer"),
  whoamiAs("superAdmin", "a super admin"),
  whoamiAs("nameless", "a member with no name"),
  whoamiAs("anonymous", "no session cookie is refused"),
  whoamiAs("unknown", "an unknown session token is refused"),
  whoamiAs("expired", "an expired session is refused"),

  // P7. `resume.upload`, `resume.download` and `resume.downloadMember` are the
  // route handlers' calls and have no tRPC procedure to run on the TypeScript
  // side; their cases come with the routes' move behind the facade.
  call("notification.mine", "a member who never saved a choice", {
    readOnly: true,
  }),
  call("notification.mine", "a saved choice", {
    readOnly: true,
    seed: savedPreferences,
  }),
  call("notification.mine", "no session cookie is refused", {
    as: "anonymous",
    readOnly: true,
  }),
  call("notification.save", "a first save", {
    input: { eventEmails: false, electionEmails: true },
  }),
  call("notification.save", "replaces a saved choice", {
    input: { eventEmails: true, electionEmails: false },
    seed: savedPreferences,
  }),
  call("notification.save", "a missing switch is refused", {
    input: { eventEmails: true },
  }),
  call("notification.save", "no session cookie is refused", {
    as: "anonymous",
    input: { eventEmails: true, electionEmails: true },
  }),
  call("resume.mine", "a member with no resume", { readOnly: true }),
  call("resume.mine", "a member with a resume", {
    readOnly: true,
    seed: savedResume,
  }),
  call("resume.mine", "no session cookie is refused", {
    as: "anonymous",
    readOnly: true,
  }),
  call("resume.remove", "deletes the member's resume", { seed: savedResume }),
  call("resume.remove", "a member with no resume is not found"),
  call("resume.remove", "no session cookie is refused", { as: "anonymous" }),

  // P11. `page.uploadImage` is the page-image route's write and has no tRPC
  // procedure to run on the TypeScript side; its case comes with the route's
  // move behind the facade.
  ...pageCases(),
  ...announcementHeadshot,
  ...election,
  ...mentorship,
];
