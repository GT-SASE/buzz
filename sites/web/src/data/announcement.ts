import "server-only";

import { unstable_cache } from "next/cache";

import { pool } from "@buzz/auth/db";
import { announcementFromRow } from "~/lib/announcement";
import { ANNOUNCEMENT_SLUG } from "~/lib/page-slug";
import { loadForRender } from "~/lib/render-load";

export const ANNOUNCEMENT_TAG = "announcement";

// Throws on a database error: unstable_cache does not store a throw, so one
// transient failure is not served for the whole revalidate window.
async function fetchAnnouncement() {
  if (!process.env.DATABASE_URL) return null;
  const { rows } = await pool.query<{
    title: string;
    description: string;
    body: string;
    published: boolean;
    updatedAt: Date;
  }>(
    `select title, description, body, published, "updatedAt"
     from buzz_page
     where slug = $1`,
    [ANNOUNCEMENT_SLUG],
  );
  const [row] = rows;
  return row ? announcementFromRow(row) : null;
}

// Same window as the page builder's cache; an officer's save drops it at once
// through `revalidateAnnouncement`, this is the ceiling if that call is missed.
const loadAnnouncement = unstable_cache(
  fetchAnnouncement,
  [ANNOUNCEMENT_TAG, "v1"],
  {
    tags: [ANNOUNCEMENT_TAG],
    revalidate: process.env.NODE_ENV === "production" ? 3600 : 60,
  },
);

/**
 * The banner to show on every public page, or null for none. Throws on a
 * database error (see `loadForRender`): the banner sits in the layout of every
 * static page, so a blip would otherwise strip it from each page regenerated
 * during it.
 */
export function getAnnouncement() {
  return loadForRender("announcement.load", loadAnnouncement, null);
}
