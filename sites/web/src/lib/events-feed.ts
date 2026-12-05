import { site } from "~/data/site";

/**
 * The feed's one URL, the canonical origin and not whichever host fetched it.
 * The Go backend writes the feed (`sites/backend/internal/eventfeed`) and a
 * rewrite in vercel.toml sends this path to it.
 */
const feedPath = "/events.ics";
export const feedUrl = `${site.url}${feedPath}`;
/** The same feed for calendar apps that register the `webcal` scheme. */
export const webcalUrl = feedUrl.replace(/^https:/, "webcal:");
