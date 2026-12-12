import { AxeBuilder } from "@axe-core/playwright";
import { chromium } from "playwright-core";

/**
 * axe on the built marketing routes. Run after `bun run vercel-build`, with
 * `next start` already serving the build on BASE_URL (default
 * http://localhost:3000). Fails on serious and critical violations only.
 * Uses the Chrome installed on the machine (the CI runner image ships it);
 * CHROME_PATH names another binary.
 *
 * A build with no DATABASE_URL has no data, so axe sees the empty states. With
 * AXE_SEEDED=1 the build was made against a database that
 * `scripts/axe-seed.mjs` filled: it adds the pages that data creates, and fails
 * a page that does not show what the seed wrote, so a build that lost its data
 * cannot pass as clean.
 */
const base = process.env.BASE_URL ?? "http://localhost:3000";
const routes =
  process.env.AXE_SEEDED === "1"
    ? (await import("./axe-seed.mjs")).routes
    : ["/", "/events", "/join", "/sponsors", "/board", "/faq"].map((path) => ({
        path,
      }));

const browser = await chromium.launch(
  process.env.CHROME_PATH
    ? { executablePath: process.env.CHROME_PATH }
    : { channel: "chrome" },
);
let failed = false;
try {
  for (const { path, has } of routes) {
    const page = await (await browser.newContext()).newPage();
    const response = await page.goto(base + path, { waitUntil: "load" });
    const { violations } = await new AxeBuilder({ page }).analyze();
    const bad = violations.filter(
      (v) => v.impact === "serious" || v.impact === "critical",
    );
    const text = (await page.locator("body").textContent()) ?? "";
    const missing = has !== undefined && !text.includes(has);
    const status = response?.status();
    const ok = !bad.length && !missing && status === 200;
    console.log(
      `${ok ? "ok  " : "FAIL"} ${path} (${violations.length} total, ${bad.length} serious/critical)`,
    );
    if (status !== 200) console.error(`  HTTP ${status}`);
    if (missing)
      console.error(`  the page does not show "${has}": built without data?`);
    for (const v of bad) {
      console.error(`  ${v.impact} ${v.id}: ${v.help}`);
      for (const n of v.nodes.slice(0, 3))
        console.error(`    ${n.target.join(" ")}`);
    }
    if (!ok) failed = true;
    await page.context().close();
  }
} finally {
  await browser.close();
}
if (failed) process.exit(1);
