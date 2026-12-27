// Throwaway, test/ios-shots branch only: opens the portal in iOS Safari inside
// Apple's simulator and photographs the whole phone screen.
//
// Safari sends no Secure cookie over plain http, so a small proxy per person
// adds the session itself. It also adds one script to each page, which does the
// step under test, measures, and reports back. Only then is the photo taken.
import { $ } from "bun";
import { writeFile } from "node:fs/promises";

const site = "http://localhost:3000";
const state = await Bun.file(
  `${process.env.RUNNER_TEMP}/shots-state.json`,
).json();
const ports = { public: 4000, member: 4001, officer: 4002 };

let job = null;
let finish = () => {};

/** Runs in the page. */
function agent() {
  document.currentScript.remove();
  const errors = [];
  const note = (text) => errors.push(String(text).slice(0, 300));
  addEventListener("error", (e) => note(`error: ${e.message}`));
  addEventListener("unhandledrejection", (e) => note(`rejected: ${e.reason}`));
  const log = console.error;
  console.error = (...args) => {
    note(`console: ${args.join(" ")}`);
    log(...args);
  };
  const wait = (ms) => new Promise((done) => setTimeout(done, ms));
  const shown = (el) => el.getClientRects().length > 0;
  const all = (css) => [...document.querySelectorAll(css)].filter(shown);
  const box = (el) => {
    if (!el) return null;
    const r = el.getBoundingClientRect();
    return Object.fromEntries(
      ["top", "bottom", "left", "right"].map((k) => [k, Math.round(r[k])]),
    );
  };
  const calls = [];
  const realFetch = window.fetch;
  window.fetch = async (...args) => {
    const url = String(args[0]?.url ?? args[0]);
    const sent = Math.round(performance.now());
    const answer = await realFetch(...args);
    if (url.includes("Feedback"))
      calls.push([url.split("/").at(-1), answer.status, sent, Math.round(performance.now()), (await answer.clone().text()).slice(0, 400)]);
    return answer;
  };
  const mores = () => all('button[aria-label^="More for"]');
  const press = async (el) => {
    if (!el) throw Error("nothing to press");
    el.click();
    await wait(900);
  };
  const named = (text) =>
    all("button, a").find((el) => el.textContent.trim() === text);
  /** Scrolls so the row's box ends `gap` px above the bottom, then opens it. */
  const openMore = async (el, gap) => {
    if (!el) throw Error("no More button");
    const row = el.parentElement;
    scrollBy({
      top: row.getBoundingClientRect().bottom - (innerHeight - gap),
      behavior: "instant",
    });
    await wait(600);
    await press(el);
    const panel = document.getElementById(el.getAttribute("aria-controls"));
    const p = box(panel);
    const b = box(document.querySelector(".portal-tabs"));
    return {
      row: box(row),
      panel: p,
      bar: b,
      clear: p.top >= 0 && (p.bottom <= b.top || p.top >= b.bottom),
    };
  };
  const steps = {
    top: () => {},
    bottom: async () => {
      scrollTo(0, document.documentElement.scrollHeight);
      await wait(900);
    },
    rate: async () => {
      const form = document.getElementById("feedback-title").closest("form");
      await press(form.querySelector('input[value="4"]'));
      form.scrollIntoView({ block: "center", behavior: "instant" });
      await wait(500);
      const sizes = all('input[name="rating"]').map((el) => box(el.parentElement));
      return { form: box(form), last: sizes.at(-1), first: sizes[0] };
    },
    rateSend: async () => {
      await steps.rate();
      const text = document.getElementById("feedback-comment");
      Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value").set.call(text, "Good snacks.");
      text.dispatchEvent(new Event("input", { bubbles: true }));
      await wait(300);
      await press(named("Send"));
      return { next: document.querySelector("#feedback-title + p")?.textContent };
    },
    results: async () => {
      const until = Date.now() + 12000;
      while (!document.getElementById("feedback-heading") && Date.now() < until)
        await wait(200);
      if (!document.getElementById("feedback-heading")) {
        scrollTo(0, document.documentElement.scrollHeight);
        await wait(600);
        return { calls, waited: true, end: document.getElementById("content").innerText.slice(-300) };
      }
      document.getElementById("feedback-heading").scrollIntoView({ block: "start", behavior: "instant" });
      scrollBy({ top: -90, behavior: "instant" });
      await wait(600);
      return { calls, after: Math.round(performance.now()) };
    },
    homeTip: async () => {
      const tip = all("details").at(-1);
      tip.open = true;
      await wait(300);
      scrollTo(0, document.documentElement.scrollHeight);
      await wait(900);
      return { tip: box(tip), bar: box(document.querySelector(".portal-tabs")) };
    },
    rsvps: async () => {
      const aside = document.querySelector('aside[aria-label="RSVPs"]');
      aside.scrollIntoView({ block: "center", behavior: "instant" });
      await wait(600);
      return { order: all('aside[aria-label], h2').map((el) => [el.tagName, el.getAttribute("aria-label") ?? el.textContent, Math.round(el.getBoundingClientRect().top + scrollY)]) };
    },
    menu: () => press(all(".portal-tabs button")[0]),
    moreLast: () => openMore(mores().at(-1), 84),
    moreAboveBar: () => openMore(mores().at(-2) ?? mores()[0], 130),
    // Just enough room to open down, so the tightest fit.
    moreTight: () => openMore(mores().at(-2) ?? mores()[0], 291),
    dialog: async () => {
      await press(named("New event"));
      await wait(700);
      return { dialog: box(all('[role="dialog"]')[0]) };
    },
    dates: async () => {
      const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value").set;
      const fields = all('input[type="date"], input[type="datetime-local"]');
      if (!fields.length) throw Error("no date fields");
      for (const el of fields) {
        set.call(el, el.type === "date" ? "2026-12-28" : "2027-09-28T18:30");
        el.dispatchEvent(new Event("input", { bubbles: true }));
      }
      await wait(1200);
      const el = all('input[type="date"], input[type="datetime-local"]')[0];
      el.scrollIntoView({ block: "center", behavior: "instant" });
      await wait(500);
      return { fields: fields.length, at: box(el) };
    },
    electionDates: async () => {
      await press(named("New election"));
      return steps.dates();
    },
    dialogDates: async () => {
      await steps.dialog();
      const result = await steps.dates();
      document.activeElement.blur();
      await wait(900);
      return result;
    },
    turnout: () => press(named("Turnout")),
    // The longest title the form takes, in the size the page gives it.
    longTitle: async () => {
      const h1 = document.querySelector("h1");
      h1.textContent = "Spring General Body Meeting and Officer Elections ".repeat(4);
      h1.style.cssText =
        "font-size:clamp(1.25rem,min(3.2vw,6vh),4rem);line-height:.95";
      await wait(500);
      return { qr: box(all('img[alt="Check-in QR code"]')[0]) };
    },
  };
  addEventListener("load", async () => {
    const { id, step } = await (await fetch("/__job")).json();
    const report = { id, errors };
    try {
      const until = Date.now() + 10000;
      while (
        document.querySelector('[aria-busy="true"]') &&
        Date.now() < until
      )
        await wait(200);
      await wait(1500);
      report.result = (await steps[step]()) ?? undefined;
    } catch (error) {
      report.failed = String(error);
    }
    const doc = document.documentElement;
    const probe = document.body.appendChild(document.createElement("div"));
    probe.style.cssText =
      "position:fixed;visibility:hidden;padding-top:env(safe-area-inset-top);padding-bottom:env(safe-area-inset-bottom)";
    const css = getComputedStyle(probe);
    report.safe = [css.paddingTop, css.paddingBottom];
    probe.remove();
    report.path = location.pathname;
    report.h1 = document.querySelector("h1")?.textContent;
    report.screen = [innerWidth, innerHeight];
    report.wider = doc.scrollWidth - doc.clientWidth;
    if (report.wider > 0)
      report.widest = all("body *")
        .filter((el) => el.getBoundingClientRect().right > doc.clientWidth + 1)
        .slice(-3)
        .map((el) => el.outerHTML.slice(0, 160));
    // Bold has to be wider than regular, or the font ignores its weight.
    const width = (weight) => {
      const el = document.body.appendChild(document.createElement("span"));
      el.style.cssText = `position:fixed;font:${weight} 40px Archivo`;
      el.textContent = "HaMn";
      const w = el.getBoundingClientRect().width;
      el.remove();
      return Math.round(w);
    };
    report.weights = [width(400), width(900)];
    report.offEdge = all("input, select, textarea, button")
      .filter((el) => {
        const { left, right } = el.getBoundingClientRect();
        return el.getAttribute("aria-hidden") !== "true" && right > innerWidth + 1 && left < innerWidth;
      })
      .map((el) => el.id || el.textContent);
    // Text under something else on the projector page.
    if (location.pathname.endsWith("/present"))
      report.hidden = all("h1, header [data-slot=badge], p, footer a")
        .filter((el) => {
          const { left, right, top, bottom } = el.getBoundingClientRect();
          if (right - left < 5) return false;
          return [top + 3, bottom - 3].some((y) => {
            const hit = document.elementFromPoint((left + right) / 2, y);
            return !hit || !(el.contains(hit) || hit.contains(el));
          });
        })
        .map((el) => el.textContent);
    // iOS zooms the page when a field with smaller text takes focus.
    report.zooms = all("input, select, textarea")
      .filter(
        (el) =>
          el.getAttribute("aria-hidden") !== "true" &&
          !["checkbox", "radio", "file", "hidden"].includes(el.type) &&
          parseFloat(getComputedStyle(el).fontSize) < 16,
      )
      .map((el) => el.name || el.id || el.getAttribute("aria-label"));
    await fetch("/__report", { method: "POST", body: JSON.stringify(report) });
  });
}

for (const [who, port] of Object.entries(ports)) {
  Bun.serve({
    port,
    idleTimeout: 60,
    async fetch(req) {
      const url = new URL(req.url);
      if (url.pathname === "/__job") return Response.json(job);
      if (url.pathname === "/__report") {
        const report = await req.json();
        if (report.id === job?.id) finish(report);
        return new Response(null, { status: 204 });
      }
      const headers = new Headers(req.headers);
      for (const name of ["host", "cookie", "accept-encoding"])
        headers.delete(name);
      if (headers.has("origin")) headers.set("origin", site);
      if (who !== "public")
        headers.set(
          "cookie",
          `__Secure-authjs.session-token=${state.sessions[who]}`,
        );
      const answer = await fetch(site + url.pathname + url.search, {
        method: req.method,
        headers,
        body: req.body ? await req.arrayBuffer() : undefined,
        redirect: "manual",
      });
      const out = new Headers(answer.headers);
      for (const name of [
        "content-encoding",
        "content-length",
        "transfer-encoding",
        "set-cookie",
        "strict-transport-security",
      ])
        out.delete(name);
      const to = out.get("location");
      if (to) out.set("location", to.replace(site, ""));
      const init = { status: answer.status, headers: out };
      if (!out.get("content-type")?.startsWith("text/html"))
        return new Response(answer.body, init);
      out.set("cache-control", "no-store");
      const html = await answer.text();
      const script = `<script>(${agent})()</script>`;
      return new Response(
        html.replace(/<head[^>]*>/, (tag) => tag + script),
        init,
      );
    },
  });
}

const open = state.openEventId;
const shots = [
  ["public", "home", "/", "top"],
  ["public", "events", "/events", "top"],
  ["public", "signin", "/portal/signin", "top"],
  ["member", "home", "/portal", "top"],
  ["member", "home-end", "/portal", "bottom"],
  ["member", "home-rate", "/portal", "rate"],
  ["officer", "feedback", `/portal/admin/events/${open}`, "results"],
  ["member", "home-tip", "/portal", "homeTip"],
  ["member", "menu", "/portal", "menu"],
  ["member", "check-in", "/portal/check-in", "top"],
  ["member", "events", "/portal/events", "top"],
  ["member", "events-end", "/portal/events", "bottom"],
  ["member", "kin", "/portal/mentorship", "top"],
  ["member", "leaderboard", "/portal/leaderboard", "top"],
  ["member", "elections", "/portal/elections", "top"],
  ["member", "committees", "/portal/committees", "top"],
  ["member", "resume", "/portal/resume", "top"],
  ["member", "settings-end", "/portal/settings", "bottom"],
  ["officer", "events", "/portal/admin", "top"],
  ["officer", "events-more-last", "/portal/admin", "moreLast"],
  ["officer", "events-more-above-bar", "/portal/admin", "moreAboveBar"],
  ["officer", "events-more-tight", "/portal/admin", "moreTight"],
  ["officer", "events-new", "/portal/admin", "dialog"],
  ["officer", "events-new-dates", "/portal/admin", "dialogDates"],
  ["officer", "audit-dates", "/portal/admin/audit", "dates"],
  ["officer", "committees-dates", "/portal/admin/committees", "dates"],
  ["officer", "elections-dates", "/portal/admin/elections", "electionDates"],
  ["officer", "turnout", "/portal/admin", "turnout"],
  ["officer", "menu", "/portal/admin", "menu"],
  ["officer", "attendance", `/portal/admin/events/${open}`, "top"],
  ["officer", "attendance-rsvps", `/portal/admin/events/${open}`, "rsvps"],
  ["officer", "present", `/portal/admin/events/${open}/present`, "top"],
  ["officer", "present-long", `/portal/admin/events/${open}/present`, "longTitle"],
  ["officer", "members", "/portal/admin/members", "top"],
  ["officer", "kin", "/portal/admin/mentorship", "top"],
  ["officer", "kin-more-last", "/portal/admin/mentorship", "moreLast"],
  ["member", "home-rate-sent", "/portal", "rateSend"],
];

const lines = [];
const say = (text) => {
  console.log(text);
  lines.push(text);
};
let id = 0;

/** Opens an address in Safari and waits for the page's own report. */
async function visit(udid, who, path, step, seconds) {
  id += 1;
  job = { id, step };
  const reported = new Promise((done) => (finish = done));
  const url = `http://localhost:${ports[who]}${path}`;
  await $`xcrun simctl openurl ${udid} ${url}`.quiet().nothrow();
  return Promise.race([
    reported,
    Bun.sleep(seconds * 1000).then(() => null),
  ]);
}
const photo = (udid, name) =>
  $`xcrun simctl io ${udid} screenshot shots/${name}.png`.quiet().nothrow();

// The same pages at laptop width, in the runner's own Chrome.
const chrome = "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome";
for (const [name, path, size] of [
  ["attendance", `/portal/admin/events/${open}`, "1366,1700"],
  ["present", `/portal/admin/events/${open}/present`, "1366,768"],
]) {
  job = { id: 0, step: "top" };
  const shot = Bun.spawn(
    [chrome, "--headless=new", "--no-first-run", `--user-data-dir=${process.env.RUNNER_TEMP}/chrome-${name}`, "--hide-scrollbars", `--window-size=${size}`, "--virtual-time-budget=12000", `--screenshot=shots/laptop-officer-${name}.png`, `http://localhost:${ports.officer}${path}`],
    { stdout: "ignore", stderr: "ignore" },
  );
  const late = setTimeout(() => shot.kill(), 60_000);
  await shot.exited;
  clearTimeout(late);
  say(`## laptop-officer-${name} saved=${await Bun.file(`shots/laptop-officer-${name}.png`).exists()}`);
}

for (const [phone, udid] of [
  ["iphone17", process.env.IPHONE_17],
  ["iphonese", process.env.IPHONE_SE],
]) {
  if (!udid) continue;
  await $`xcrun simctl bootstatus ${udid} -b`.quiet().nothrow();
  await $`xcrun simctl status_bar ${udid} override --time 9:41`
    .quiet()
    .nothrow();
  // Safari's first start is slow, and its first page may be lost to a welcome.
  let ready = null;
  for (let n = 0; n < 5 && !ready; n += 1)
    ready = await visit(udid, "public", "/", "top", 45);
  if (!ready) {
    say(`## ${phone} FAILED: Safari never answered`);
    await photo(udid, `${phone}-stuck`);
    continue;
  }
  for (const [who, name, path, step] of shots.filter(([, n]) => /^attendance|^present$/.test(n))) {
    const label = `${phone}-${who}-${name}`;
    const report =
      (await visit(udid, who, path, step, 30)) ??
      (await visit(udid, who, path, step, 30));
    await Bun.sleep(400);
    await photo(udid, label);
    if (!report) {
      say(`## ${label} FAILED: no report`);
      continue;
    }
    const { result, errors, zooms } = report;
    say(
      `## ${label} h1=${JSON.stringify(report.h1)} screen=${report.screen} safe=${report.safe} ${result ? JSON.stringify(result) : ""}`,
    );
    const bad = [
      report.failed && `FAILED ${report.failed}`,
      report.path !== path && `REDIRECTED ${report.path}`,
      report.wider > 0 &&
        `OVERFLOW ${report.wider}px ${report.widest?.join(" ")}`,
      result?.clear === false && "COVERED",
      report.weights[0] === report.weights[1] && "THIN: weights ignored",
      report.offEdge.length > 0 && `OFF THE EDGE ${report.offEdge}`,
      report.hidden?.length > 0 && `HIDDEN ${report.hidden.join(" / ")}`,
      zooms.length > 0 && `ZOOMS ${zooms.join(", ")}`,
      ...errors,
    ].filter(Boolean);
    for (const line of bad) say(`  ! ${line}`);
  }
  await $`xcrun simctl shutdown ${udid}`.quiet().nothrow();
}
await writeFile("shots/report.txt", lines.join("\n") + "\n");
process.exit(0);
