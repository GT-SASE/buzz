import { siteUrl } from "./site-url.mjs";

/**
 * Loads the pages people actually hit on the live site and exits non-zero if
 * any is down. The site URL comes from sites/web/src/data/site.ts so there is
 * one place to change it; SMOKE_URL overrides it.
 */
const base = siteUrl(process.env.SMOKE_URL);

// The Go backend answers /api/backend/version (vercel.toml). The smoke workflow
// sets SMOKE_COMMIT to the deployed commit, which the backend must report, so a
// stale backend behind a fresh site fails here.
const commit = process.env.SMOKE_COMMIT?.slice(0, 7);

/** [path, text the page must contain] */
const checks = [
  ["/", "Find your people"],
  ["/events", "Events"],
  ["/about", "SASE"],
  ["/join", "Join"],
  ["/contact", "Contact"],
  ["/portal/signin", "Continue with Google"],
  ["/manifest.webmanifest", '"icons"'],
  ["/favicon.ico", null],
  ["/sitemap.xml", "<urlset"],
  ["/api/backend/version", commit ? `"commit":"${commit}"` : '"version"'],
];

let failed = 0;
for (const [path, expected] of checks) {
  const url = base + path;
  try {
    const response = await fetch(url, { redirect: "follow" });
    const body = expected ? await response.text() : "";
    const ok = response.ok && (expected === null || body.includes(expected));
    console.log(`${ok ? "ok  " : "FAIL"} ${response.status} ${path}`);
    if (!ok) failed++;
  } catch (error) {
    console.log(`FAIL ${path} ${error}`);
    failed++;
  }
}

if (failed > 0) {
  console.error(`${failed} of ${checks.length} checks failed on ${base}`);
  process.exit(1);
}
console.log(`All ${checks.length} checks passed on ${base}`);
