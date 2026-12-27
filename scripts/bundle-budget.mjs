import { readFileSync } from "node:fs";
import { gzipSync } from "node:zlib";
import { runInNewContext } from "node:vm";

/**
 * Per-route bundle budget. Run after `bun run vercel-build`.
 *
 * The size of a route is the gzipped total of the script and stylesheet files
 * a browser fetches to load it (the same files every time for one source
 * tree, so the number is deterministic). Files browsers do not fetch are left
 * out: the `<script nomodule>` polyfill chunk (about 40 kB gzipped) is for
 * browsers without module support. A route fails when it passes its budget.
 * Budgets are the measured size plus 10%, rounded up to a whole KiB: real
 * growth fails CI, build-to-build noise does not. When a route grows on
 * purpose, raise its line in the same PR and say why.
 *
 * Marketing pages are prerendered, so their HTML lists the files. Portal pages
 * render per request and have no HTML; the build writes the files each one
 * needs (its own chunks, its layouts' and the root runtime) to its
 * page_client-reference-manifest.js. A portal page with no budget line fails,
 * so a new page has to be budgeted. Chunks a page loads later through
 * next/dynamic are in neither source and are not counted.
 *
 * Usage: bun scripts/bundle-budget.mjs [--print]
 */
const next = new URL("../sites/web/.next/", import.meta.url);

/** @typedef {{ bytes: number, files: number }} Size */

// route -> prerendered file under .next/server/app, budget in gzipped bytes.
/** @type {Record<string, [file: string, budget: number]>} */
const PRERENDERED = {
  "/": ["index.html", 191488],
  "/about": ["about.html", 191488],
  "/board": ["board.html", 191488],
  "/contact": ["contact.html", 191488],
  "/discord": ["discord.html", 191488],
  "/events": ["events.html", 194560],
  "/faq": ["faq.html", 191488],
  "/join": ["join.html", 191488],
  "/programs": ["programs.html", 191488],
  "/sponsors": ["sponsors.html", 191488],
  "/status": ["status.html", 195584],
  "/website-team": ["website-team.html", 191488],
  "/portal/signin": ["portal/signin.html", 193536],
};

// Portal route (route groups dropped) -> budget in gzipped bytes.
/** @type {Record<string, number>} */
const ON_DEMAND = {
  // The phone's bottom bar and its styles add about 1.7 kB to every member
  // page, more than the room "/portal" and "/portal/leaderboard" had, so both
  // are raised 2 KiB.
  // The home now RSVPs from its Upcoming tab, so it ships what /portal/events
  // ships (Connect, React Query, sonner) and ui-sdk's tabs.
  "/portal": 323584,
  "/portal/admin": 362496,
  "/portal/admin/announcement": 299008,
  "/portal/admin/audit": 309248,
  "/portal/admin/committees": 346112,
  "/portal/admin/committees/[id]": 321536,
  "/portal/admin/elections": 352256,
  "/portal/admin/events/[id]": 329728,
  "/portal/admin/events/[id]/present": 303104,
  "/portal/admin/handover": 346112,
  "/portal/admin/members": 307200,
  "/portal/admin/members/[id]": 346112,
  "/portal/admin/mentorship": 346112,
  "/portal/admin/pages": 301056,
  "/portal/admin/pages/[id]": 319488,
  "/portal/admin/pages/new": 319488,
  "/portal/admin/site-content": 319488,
  "/portal/check-in": 312320,
  "/portal/committees": 323584,
  "/portal/elections": 324608,
  "/portal/events": 306176,
  "/portal/leaderboard": 226304,
  "/portal/mentorship": 322560,
  "/portal/resume": 338944,
  "/portal/settings": 324608,
};

/**
 * @param {URL} dir
 * @param {Iterable<string>} files paths under dir, with or without `/_next/`
 * @returns {Size}
 */
function gzippedTotal(dir, files) {
  const distinct = new Set([...files].map((f) => f.replace(/^\/_next\//, "")));
  let bytes = 0;
  for (const file of distinct) {
    bytes += gzipSync(readFileSync(new URL(file, dir))).length;
  }
  return { bytes, files: distinct.size };
}

/**
 * A prerendered page: every script and stylesheet its HTML names, minus the
 * `<script nomodule>` tags.
 *
 * @param {URL} dir the .next folder
 * @param {string} file the page's HTML under server/app
 */
export function measureHtml(dir, file) {
  const html = readFileSync(new URL(`server/app/${file}`, dir), "utf8").replace(
    /<script\b[^>]*\snomodule\b[^>]*>/gi,
    "",
  );
  return gzippedTotal(
    dir,
    [...html.matchAll(/\/_next\/static\/[^"'\s)<>]+?\.(?:js|css)/g)].map(
      (m) => m[0],
    ),
  );
}

/**
 * Whether a prerendered page shows its heading before any script runs. React
 * puts a large Suspense boundary's content in `<div hidden id="S:0">` at the end
 * of the page, so a loading.tsx over a static page shows its skeleton first.
 *
 * @param {URL} dir the .next folder
 * @param {string} file the page's HTML under server/app
 */
export function paintsWithoutScript(dir, file) {
  const [shown = ""] = readFileSync(
    new URL(`server/app/${file}`, dir),
    "utf8",
  ).split('<div hidden id="S:');
  return shown.includes("<h1");
}

/**
 * A page rendered per request: the root runtime (`rootMainFiles`) plus the
 * chunks and stylesheets its client reference manifest lists for the page and
 * its layouts. The manifest is a script, not JSON; it only fills in
 * `__RSC_MANIFEST`, so it runs in an empty context. For a prerendered page
 * this adds up to what measureHtml finds.
 *
 * @param {URL} dir the .next folder
 * @param {string} key the page's key in server/app-paths-manifest.json
 */
export function measureManifest(dir, key) {
  /** @type {{ __RSC_MANIFEST?: Record<string, { entryJSFiles: Record<string, string[]>, entryCSSFiles: Record<string, { path: string }[]> }> }} */
  const context = {};
  runInNewContext(
    readFileSync(
      new URL(`server/app${key}_client-reference-manifest.js`, dir),
      "utf8",
    ),
    context,
  );
  const [page] = Object.values(context.__RSC_MANIFEST ?? {});
  if (!page) throw new Error(`no client reference manifest for ${key}`);
  /** @type {{ rootMainFiles: string[] }} */
  const { rootMainFiles } = JSON.parse(
    readFileSync(new URL("build-manifest.json", dir), "utf8"),
  );
  return gzippedTotal(dir, [
    ...rootMainFiles,
    ...Object.values(page.entryJSFiles).flat(),
    ...Object.values(page.entryCSSFiles).flatMap((css) =>
      css.map((f) => f.path),
    ),
  ]);
}

/**
 * The portal pages of a build, public route (route groups dropped) -> key.
 * Prerendered pages are measured from their HTML instead.
 *
 * @param {URL} dir the .next folder
 * @returns {Record<string, string>}
 */
function portalPages(dir) {
  const paths = Object.keys(
    JSON.parse(
      readFileSync(new URL("server/app-paths-manifest.json", dir), "utf8"),
    ),
  );
  /** @type {Record<string, string>} */
  const pages = {};
  for (const key of paths) {
    if (!key.startsWith("/portal/") || !key.endsWith("/page")) continue;
    const route = key.replace(/\/\([^/]+\)/g, "").replace(/\/page$/, "");
    if (!(route in PRERENDERED)) pages[route] = key;
  }
  return pages;
}

if (import.meta.main) {
  const print = process.argv.includes("--print");
  const kb = (/** @type {number} */ n) => `${(n / 1024).toFixed(1)} kB`;
  const pages = portalPages(next);
  /** @type {[route: string, budget: number | undefined, size: Size][]} */
  const rows = [];
  for (const [route, [file, budget]] of Object.entries(PRERENDERED)) {
    rows.push([route, budget, measureHtml(next, file)]);
  }
  for (const [route, key] of Object.entries(pages)) {
    rows.push([route, ON_DEMAND[route], measureManifest(next, key)]);
  }

  let failed = false;
  for (const [route, budget, { bytes, files }] of rows) {
    if (print) {
      console.log(`${route}\t${bytes}\t(${files} files, ${kb(bytes)})`);
    } else if (budget === undefined) {
      failed = true;
      console.error(
        `FAIL ${route}: ${kb(bytes)} (${files} files) has no budget line in scripts/bundle-budget.mjs`,
      );
    } else if (bytes > budget) {
      failed = true;
      console.error(
        `FAIL ${route}: ${kb(bytes)} > budget ${kb(budget)}, over by ${bytes - budget} B (${files} files)`,
      );
    } else {
      console.log(`ok   ${route}: ${kb(bytes)} <= ${kb(budget)}`);
    }
  }
  for (const [route, [file]] of Object.entries(PRERENDERED)) {
    // Sign-in sits under portal/loading.tsx, which the signed-in pages need.
    if (
      !print &&
      !route.startsWith("/portal") &&
      !paintsWithoutScript(next, file)
    ) {
      failed = true;
      console.error(`FAIL ${route}: its content is hidden until a script runs`);
    }
  }
  for (const route of Object.keys(ON_DEMAND)) {
    if (!print && !(route in pages)) {
      failed = true;
      console.error(`FAIL ${route}: budget line for a page this build lacks`);
    }
  }
  if (failed) process.exit(1);
}
