/**
 * The live site's origin, from `SITE_URL`, or from Vercel's production domain
 * where that is set. `override` (an env var at the call site) wins. A script
 * that probes the live site has no sensible default, so it stops when nothing
 * names one: run it with SITE_URL set (`SITE_URL=http://localhost:3000` for a
 * dev server).
 */
export function siteUrl(override, env = process.env) {
  const production = env.VERCEL_PROJECT_PRODUCTION_URL;
  const origin =
    override ||
    env.SITE_URL ||
    (production ? `https://${production}` : undefined);
  if (!origin) throw new Error("Set SITE_URL to the site's origin.");
  return origin.replace(/\/+$/, "");
}
