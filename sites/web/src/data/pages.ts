import "server-only";

import { unstable_cache } from "next/cache";

import { pool } from "@buzz/auth/db";
import {
  ANNOUNCEMENT_SLUG,
  isValidPageSlug,
  pageSlugProblem,
} from "~/lib/page-slug";
import { loadForRender } from "~/lib/render-load";

export const PAGES_TAG = "pages";

// Throws on a database error: unstable_cache does not store a throw, so one
// transient failure is not served for the whole revalidate window.
async function fetchPage(slug: string) {
  if (!process.env.DATABASE_URL) return null;
  const { rows } = await pool.query<{
    title: string;
    description: string;
    body: string;
  }>(
    `select title, description, body
     from buzz_page
     where slug = $1 and published`,
    [slug],
  );
  return rows[0] ?? null;
}

const loadPage = unstable_cache(fetchPage, [PAGES_TAG, "v1"], {
  tags: [PAGES_TAG],
  revalidate: process.env.NODE_ENV === "production" ? 3600 : 60,
});

// unstable_cache stores JSON, so the date travels as an ISO string.
async function fetchPublishedList() {
  if (!process.env.DATABASE_URL) return [];
  // The site banner is a published row too, but not a page.
  const { rows } = await pool.query<{ slug: string; updatedAt: Date }>(
    `select slug, "updatedAt"
     from buzz_page
     where published and slug <> $1
     order by slug asc`,
    [ANNOUNCEMENT_SLUG],
  );
  return rows.map((row) => ({
    slug: row.slug,
    updatedAt: row.updatedAt.toISOString(),
  }));
}

const loadPublishedList = unstable_cache(
  fetchPublishedList,
  [PAGES_TAG, "list", "v1"],
  {
    tags: [PAGES_TAG],
    revalidate: process.env.NODE_ENV === "production" ? 3600 : 60,
  },
);

/**
 * Every published page's slug and last edit, for the sitemap. Throws on a
 * database error (see `loadForRender`), so a blip does not become a sitemap
 * without pages.
 */
export async function getPublishedPageList() {
  const rows = await loadForRender("pages.list", loadPublishedList, []);
  return rows.map((row) => ({
    slug: row.slug,
    updatedAt: new Date(row.updatedAt),
  }));
}

/**
 * A published page's content, or null for a draft, a missing slug, or no
 * database. Throws on a database error rather than answering "not found", so
 * a blip does not become a cached 404 (see `loadForRender`).
 */
export async function getPublishedPage(slug: string) {
  if (!isValidPageSlug(slug)) return null;
  return loadForRender("pages.load", () => loadPage(slug), null);
}

/**
 * Where an old page address should go, or null. A redirect row names the
 * page, not a target slug, so the answer is always the page's current slug
 * and a page renamed twice is still one hop. Nothing is returned when the
 * slug is unusable (reserved, malformed), when a live page owns it, or when
 * the page is a draft again.
 */
async function pageRedirectTarget(slug: string): Promise<string | null> {
  if (pageSlugProblem(slug) !== null) return null;
  const live = await pool.query(
    `select 1 from buzz_page where slug = $1 and published`,
    [slug],
  );
  if (live.rows.length > 0) return null;
  const { rows } = await pool.query<{ slug: string }>(
    `select p.slug
     from buzz_page_redirect r
     join buzz_page p on p.id = r."pageId"
     where r."fromSlug" = $1 and p.published and p.slug <> $1
     limit 1`,
    [slug],
  );
  const row = rows[0];
  if (!row || pageSlugProblem(row.slug) !== null) return null;
  return row.slug;
}

// Throws on any database error, including a missing table before migration
// 0019: unstable_cache does not store a throw, so "no redirects yet" is never
// remembered past the migration.
const loadRedirect = unstable_cache(
  (slug: string) => pageRedirectTarget(slug),
  [PAGES_TAG, "redirect", "v1"],
  {
    tags: [PAGES_TAG],
    revalidate: process.env.NODE_ENV === "production" ? 3600 : 60,
  },
);

/**
 * The current address of a page that used to live at `slug`, or null (no
 * redirect, a live page owns the slug, or no database). Throws on a database
 * error, like `getPublishedPage`: the answer decides between a 308 and a 404.
 */
export async function getPageRedirect(slug: string) {
  if (!process.env.DATABASE_URL || !isValidPageSlug(slug)) return null;
  return loadForRender("pages.redirect", () => loadRedirect(slug), null);
}
