import type { MetadataRoute } from "next";

import { getEventsSince } from "~/data/chapter-events";
import { getPublishedPageList } from "~/data/pages";
import { isSettled } from "~/lib/event-time";
import { buildSitemap } from "~/lib/sitemap";

export default async function sitemap(): Promise<MetadataRoute.Sitemap> {
  const [pages, events] = await Promise.all([
    getPublishedPageList(),
    getEventsSince(),
  ]);
  const now = new Date();
  return buildSitemap(
    pages,
    events.map((event) => ({ ...event, upcoming: !isSettled(event, now) })),
  );
}
