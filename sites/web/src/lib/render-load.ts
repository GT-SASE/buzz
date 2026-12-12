import { PHASE_PRODUCTION_BUILD } from "next/constants";

import { logLoadError } from "~/lib/log-error";

/** True while `next build` prerenders: no earlier copy of any page exists yet. */
export const isBuilding = () =>
  process.env.NEXT_PHASE === PHASE_PRODUCTION_BUILD;

/**
 * Run the loader of a page that Next renders once and then serves from its
 * cache (static and ISR pages, the sitemap). A database error is rethrown:
 * Next does not store a render that throws, keeps the last good copy when a
 * revalidation throws, and tries again on a later request. Returning an empty
 * value instead would be stored over the good copy: a cached 404, an empty
 * calendar, a board that lost its names.
 *
 * `next build` is the one place with no earlier copy, and a database that is
 * down must not stop the build, so there the error is logged and `fallback` is
 * rendered; the page refreshes at its next revalidation.
 */
export async function loadForRender<T>(
  event: string,
  load: () => Promise<T>,
  fallback: T,
): Promise<T> {
  try {
    return await load();
  } catch (error) {
    if (!isBuilding()) throw error;
    logLoadError(event, error);
    return fallback;
  }
}
