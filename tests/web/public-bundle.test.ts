import { describe, expect, it } from "bun:test";
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

const src = join(import.meta.dir, "../../sites/web/src");

/**
 * These client files load on every public page: the nav shell and the
 * marketing error boundary in the page's own JS, the sign-in card and the
 * portal error boundary because every Join link prefetches that route. The
 * uptime board loads on /status. `cn` brings tailwind-merge (~28 kB decoded),
 * `Button` and `Alert` bring cva and Slot, lucide-react brings its icon
 * runtime, and the `~/components/site` barrel brings all of them. Static
 * markup belongs on the server, passed in as a prop, as `SiteNav`, the sign-in
 * page and the status page do.
 */
const lean = [
  "components/site/site-nav-shell.tsx",
  "components/site/error-alert.tsx",
  "components/site/recruiting-gate.tsx",
  "app/(marketing)/error.tsx",
  "app/portal/error.tsx",
  "app/portal/signin/sign-in-card.tsx",
  "components/site/uptime-board.tsx",
];
const heavy =
  /from "(lucide-react|~\/lib\/utils|~\/components\/ui\/[^"]+|~\/components\/site(?:\/layout)?)"/;

/**
 * Public additions that must stay server markup: the announcement banner (its
 * dismiss is an inline script, run by the tiny `InlineScript`), the sponsor wall and
 * the pages that carry them. A "use client" here would ship them, and their
 * imports, to every visitor.
 */
const serverOnly = [
  "components/site/announcement.tsx",
  "components/site/announcement-slot.tsx",
  "components/site/sponsor-wall.tsx",
  "app/(marketing)/layout.tsx",
  "app/(marketing)/faq/page.tsx",
  "app/(marketing)/sponsors/page.tsx",
];

const specifiers = (file: string) =>
  [
    ...readFileSync(join(src, file), "utf8").matchAll(
      /(?:from|import)\s+"([^"]+)"/g,
    ),
  ].map((match) => match[1]);

describe("public client bundle", () => {
  it.each(lean)("%s imports no icon library, cn or ui kit", (file) => {
    expect(readFileSync(join(src, file), "utf8")).not.toMatch(heavy);
  });

  it.each(serverOnly)("%s is not a client module", (file) => {
    expect(readFileSync(join(src, file), "utf8")).not.toMatch(
      /^\s*["']use client["']/m,
    );
  });
});

/**
 * The RSVP island ships on every /events page. It talks to the tRPC endpoint
 * with `fetch`, so none of the portal's data layer may come with it, and it
 * may import nothing beyond React and its own fetch helpers.
 */
describe("RSVP island", () => {
  it("imports only React and its fetch helpers", () => {
    expect(specifiers("components/site/rsvp.tsx").sort()).toEqual([
      "react",
      "~/lib/rsvp-client",
    ]);
  });

  it("keeps the fetch helpers free of imports", () => {
    expect(specifiers("lib/rsvp-client.ts")).toEqual([]);
  });
});

/**
 * ui-sdk's stylesheet is 94 kB raw. `globals.css` loads on every page, so an
 * `@import` of it there is render-blocking CSS for every visitor. It lives in
 * `styles/ui-sdk.css`, which only the member layout imports (the vendored UI's
 * `data-slot` parts lean on its rules, so all member pages need it, not just
 * the ones that render a ui-sdk component).
 */
describe("ui-sdk stylesheet", () => {
  const read = (file: string) => readFileSync(join(src, file), "utf8");
  const sources = (readdirSync(src, { recursive: true }) as string[])
    .map((file) => file.replaceAll("\\", "/"))
    .filter((file) => /\.tsx?$/.test(file));
  const member = "app/portal/(member)/";

  it("is not imported by globals.css", () => {
    expect(read("styles/globals.css")).not.toMatch(/@import\s+"@ui-sdk\//);
  });

  it("keeps the ui-sdk layer lowest on every page and puts web.css in it", () => {
    expect(read("styles/globals.css")).toMatch(
      /^@layer ui-sdk;\n@import "tailwindcss";$/m,
    );
    expect(read("styles/ui-sdk.css")).toMatch(
      /^@import "@ui-sdk\/core\/web\.css" layer\(ui-sdk\);$/m,
    );
  });

  it("is imported by the member layout and nothing else", () => {
    const importers = sources.filter((file) =>
      /^import "~\/styles\/ui-sdk\.css";$/m.test(read(file)),
    );
    expect(importers).toEqual([`${member}layout.tsx`]);
  });

  it("is only needed under the member layout", () => {
    const users = sources.filter((file) =>
      read(file).includes('from "@ui-sdk/react'),
    );
    expect(users.length).toBeGreaterThan(0);
    for (const file of users) expect(file.startsWith(member), file).toBe(true);
  });
});

/**
 * The recruiting gate ships on /join and /website-team and hides a notice the
 * hourly prerender can leave up past its close time. The notice itself stays
 * server markup, passed in as `children`, so the gate may import React and
 * nothing else.
 */
describe("recruiting gate", () => {
  it("imports only React", () => {
    expect(specifiers("components/site/recruiting-gate.tsx")).toEqual([
      "react",
    ]);
  });
});

/** It ships on every public page, for the announcement banner. */
describe("inline script", () => {
  it("imports nothing", () => {
    expect(specifiers("components/site/inline-script.tsx")).toEqual([]);
  });
});
