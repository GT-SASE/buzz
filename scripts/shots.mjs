// Throwaway, shots/portal branch only: full-page screenshots of every portal
// page for a member and an officer, and shots/report.txt with what went wrong.
import { AxeBuilder } from "@axe-core/playwright";
import { mkdir, readFile, writeFile } from "node:fs/promises";
import { chromium } from "playwright-core";

const base = "http://localhost:3000";
const state = JSON.parse(
  await readFile(`${process.env.RUNNER_TEMP}/shots-state.json`, "utf8"),
);
const sizes = {
  phone: {
    viewport: { width: 390, height: 844 },
    isMobile: true,
    hasTouch: true,
  },
  laptop: { viewport: { width: 1280, height: 800 } },
};

const memberPages = [
  ["home", "/portal"],
  ["check-in", "/portal/check-in"],
  ["events", "/portal/events"],
  ["leaderboard", "/portal/leaderboard"],
  ["kin", "/portal/mentorship"],
  ["resume", "/portal/resume"],
  ["elections", "/portal/elections"],
  ["committees", "/portal/committees"],
  ["settings", "/portal/settings"],
  ["not-found", "/portal/no-such-page"],
];
const adminPages = [
  ["admin-events", "/portal/admin"],
  ["admin-event", `/portal/admin/events/${state.eventId}`],
  ["admin-event-open", `/portal/admin/events/${state.openEventId}`],
  ["admin-present", `/portal/admin/events/${state.openEventId}/present`],
  ["admin-members", "/portal/admin/members"],
  ["admin-member", `/portal/admin/members/${state.memberId}`],
  ["admin-handover", "/portal/admin/handover"],
  ["admin-kin", "/portal/admin/mentorship"],
  ["admin-committees", "/portal/admin/committees"],
  ["admin-application", `/portal/admin/committees/${state.applicationId}`],
  ["admin-elections", "/portal/admin/elections"],
  ["admin-banner", "/portal/admin/announcement"],
  ["admin-pages", "/portal/admin/pages"],
  ["admin-page-new", "/portal/admin/pages/new"],
  ["admin-page", `/portal/admin/pages/${state.pageId}`],
  ["admin-site-content", "/portal/admin/site-content"],
  ["admin-audit", "/portal/admin/audit"],
];

const report = [];
const dir = "shots";
await mkdir(dir, { recursive: true });
const browser = await chromium.launch({ channel: "chrome" });

/** The elements that stick out to the right and are not clipped by a parent. */
function overflow() {
  const doc = document.documentElement;
  if (doc.scrollWidth <= doc.clientWidth) return null;
  const clipped = (el) => {
    let p = el.parentElement;
    while (p && p !== document.body) {
      if (getComputedStyle(p).overflowX !== "visible") return true;
      p = p.parentElement;
    }
    return false;
  };
  const out = [...document.body.querySelectorAll("*")].filter(
    (el) =>
      el.getBoundingClientRect().right > doc.clientWidth + 0.5 && !clipped(el),
  );
  const deepest = out.filter(
    (el) => !out.some((o) => o !== el && el.contains(o)),
  );
  return {
    by: doc.scrollWidth - doc.clientWidth,
    elements: deepest.slice(0, 4).map((el) => {
      const right = Math.round(el.getBoundingClientRect().right);
      const text = (el.textContent ?? "").trim().slice(0, 60);
      return `<${el.tagName.toLowerCase()} class="${el.getAttribute("class") ?? ""}"> right=${right} "${text}"`;
    }),
  };
}

async function settle(page) {
  await page
    .waitForLoadState("networkidle", { timeout: 15_000 })
    .catch(() => {});
  await page.waitForTimeout(700);
}

async function visit(who, size, name, path, after) {
  const label = `${size}-${who}-${name}`;
  const context = await browser.newContext({
    ...sizes[size],
    timezoneId: "America/New_York",
  });
  const notes = [];
  try {
    await context.addCookies([
      {
        name: "__Secure-authjs.session-token",
        value: state.sessions[who],
        domain: "localhost",
        path: "/",
        httpOnly: true,
        secure: true,
        sameSite: "Lax",
      },
    ]);
    const page = await context.newPage();
    page.on("console", (m) => {
      if (m.type() === "error" || m.type() === "warning")
        notes.push(`console ${m.type()}: ${m.text().slice(0, 300)}`);
    });
    page.on("pageerror", (e) =>
      notes.push(`pageerror: ${e.message.slice(0, 300)}`),
    );
    page.on("response", (r) => {
      if (r.status() >= 400)
        notes.push(`response ${r.status()} ${r.url().replace(base, "")}`);
    });
    const response = await page.goto(base + path, { waitUntil: "load" });
    await settle(page);
    const final = new URL(page.url()).pathname;
    const h1 = await page
      .locator("h1")
      .first()
      .textContent({ timeout: 2000 })
      .catch(() => null);
    report.push(
      `\n## ${label} ${path} HTTP ${response?.status()} h1=${JSON.stringify(h1)}`,
    );
    if (final !== path) {
      report.push(`redirected to ${final}`);
      return;
    }
    if (after) {
      await after(page);
      await settle(page);
    }
    const wide = await page.evaluate(overflow);
    if (wide) {
      notes.push(`OVERFLOW ${wide.by}px`);
      for (const el of wide.elements) notes.push(`  ${el}`);
    }
    // An open menu is a shot of what is on screen, not of the whole page.
    await page.screenshot({
      path: `${dir}/${label}.png`,
      fullPage: !/-menu|-more/.test(label),
    });
    const { violations } = await new AxeBuilder({ page }).analyze();
    for (const v of violations) {
      if (v.impact !== "serious" && v.impact !== "critical") continue;
      notes.push(`axe ${v.impact} ${v.id}: ${v.help} (${v.nodes.length})`);
      for (const n of v.nodes.slice(0, 3))
        notes.push(
          `  ${n.target.join(" ")} :: ${(n.any[0]?.message ?? "").slice(0, 160)}`,
        );
    }
  } catch (error) {
    report.push(`\n## ${label} ${path}`);
    notes.push(`FAILED: ${error.message.split("\n").slice(0, 3).join(" | ")}`);
  } finally {
    report.push(...new Set(notes));
    await context.close();
  }
}

const tab = (label) => (page) =>
  page.getByRole("tab", { name: label }).click({ timeout: 5000 });
const phoneMenu = (page) =>
  page
    .getByRole("navigation", { name: "Portal tabs" })
    .getByRole("button", { name: "Menu" })
    .click({ timeout: 5000 });
const more = (page) =>
  page
    .getByRole("button", { name: /^More / })
    .first()
    .click({ timeout: 5000 });

for (const size of Object.keys(sizes)) {
  for (const who of ["member", "officer"]) {
    for (const [name, path] of [...memberPages, ...adminPages]) {
      await visit(who, size, name, path);
    }
    for (const label of ["Upcoming", "Check-ins", "Leaderboard"]) {
      const name = `home-tab-${label.toLowerCase()}`;
      await visit(who, size, name, "/portal", tab(label));
    }
    if (size === "phone") await visit(who, size, "menu", "/portal", phoneMenu);
  }
  if (size === "phone")
    await visit(
      "officer",
      size,
      "menu-officer-view",
      "/portal/admin",
      phoneMenu,
    );
  await visit("officer", size, "admin-events-more", "/portal/admin", more);
  await visit(
    "officer",
    size,
    "admin-kin-more",
    "/portal/admin/mentorship",
    more,
  );
  await visit("officer", size, "admin-events-turnout", "/portal/admin", (page) =>
    page.getByText("Turnout", { exact: true }).first().click({ timeout: 5000 }),
  );
}

await browser.close();
await writeFile(`${dir}/report.txt`, report.join("\n") + "\n");
console.log(report.join("\n"));
