type Env = Record<string, string | undefined>;

/** An env value, or undefined when it is unset or blank. */
function value(env: Env, name: string) {
  const raw = env[name]?.trim();
  return raw === "" ? undefined : raw;
}

/**
 * The site's public origin, no trailing slash. Every canonical URL, the
 * sitemap, robots.txt, OG image URLs, check-in QR codes and the Auth.js
 * redirect proxy are built from it.
 *
 * `SITE_URL` wins. On Vercel it is the project's production domain, which a
 * preview shares on purpose: canonical URLs and Google's one registered
 * callback stay on production. Anywhere else it is the dev server.
 */
export function resolveSiteUrl(env: Env): string {
  const explicit = value(env, "SITE_URL");
  if (explicit) return explicit.replace(/\/+$/, "");

  const production = value(env, "VERCEL_PROJECT_PRODUCTION_URL");
  if (production) return `https://${production}`;

  // A deploy must never ship localhost canonicals, so it stops here instead.
  // A deploy has a VERCEL_ENV (production or preview), or at least VERCEL=1;
  // `vercel dev` (VERCEL_ENV=development) is dev.
  const kind = value(env, "VERCEL_ENV");
  if (kind !== "development" && (kind !== undefined || env.VERCEL === "1")) {
    throw new Error(
      "SITE_URL is not set and Vercel sent no VERCEL_PROJECT_PRODUCTION_URL. Set SITE_URL to the public origin, or turn on Automatically expose System Environment Variables.",
    );
  }
  return "http://localhost:3000";
}

/**
 * Where the /status page reads the uptime JSON that the uptime workflow
 * publishes on the `uptime-data` branch, or undefined when nothing says which
 * repository this is (a local checkout): the page then reports the history as
 * unavailable. Vercel names the repository it built from; GitHub Actions names
 * the one it runs in.
 */
export function resolveUptimeUrl(env: Env): string | undefined {
  const explicit = value(env, "NEXT_PUBLIC_UPTIME_URL");
  if (explicit) return explicit;

  const owner = value(env, "VERCEL_GIT_REPO_OWNER");
  const slug = value(env, "VERCEL_GIT_REPO_SLUG");
  const repository =
    owner && slug ? `${owner}/${slug}` : value(env, "GITHUB_REPOSITORY");
  return repository
    ? `https://raw.githubusercontent.com/${repository}/uptime-data/uptime.json`
    : undefined;
}
