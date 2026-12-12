import { readFileSync } from "node:fs";
import { describe, expect, it } from "bun:test";

import { safeRedirectPath } from "~/app/portal/_lib/paths";

type Rewrite = { source: string; destination: string | { service?: string } };

const config = Bun.TOML.parse(readFileSync("vercel.toml", "utf8")) as {
  rewrites: Rewrite[];
  redirects?: unknown;
  routes?: unknown;
};
const { rewrites } = config;

/** The last rewrite: everything else goes to the Next app. */
const isFrontendCatchAll = (rewrite: Rewrite) =>
  rewrite.source === "/(.*)" &&
  typeof rewrite.destination === "object" &&
  rewrite.destination.service === "frontend";

/**
 * Every address vercel.toml sends to the Go backend is not a page, so the
 * sign-in `from` must never lead there: it is followed without a click, which
 * would run a backend route as a same-origin request. `safeRedirectPath` keeps
 * its own list of those addresses; a rewrite added without updating it fails
 * here.
 */
describe("sign-in `from` and the backend rewrites", () => {
  // Deny by default: every rewrite but the frontend catch-all leaves the Next
  // app, whatever its destination, so every one must be refused.
  const backend = rewrites.filter((rewrite) => !isFrontendCatchAll(rewrite));

  it("finds the backend rewrites and the catch-all", () => {
    expect(backend.length).toBeGreaterThan(0);
    expect(rewrites.some(isFrontendCatchAll)).toBe(true);
  });

  it("has no redirects or routes, which the router would follow with cookies", () => {
    expect(config.redirects).toBeUndefined();
    expect(config.routes).toBeUndefined();
  });

  for (const { source } of backend) {
    it(`refuses ${source}`, () => {
      // Only literal text and `(.*)` groups: another syntax needs a real
      // path-to-regexp, so it fails here instead of being read wrongly.
      expect(source).toMatch(/^(?:[\w/.-]|\(\.\*\))*$/);
      for (const sample of ["x", "a/b"]) {
        const path = source.replaceAll("(.*)", sample);
        expect(
          new RegExp(`^${source}$`).test(path),
          "a path the source matches",
        ).toBe(true);
        expect(safeRedirectPath(path)).toBe("/portal");
        expect(safeRedirectPath(`${path}?rsvp=1`)).toBe("/portal");
      }
    });
  }
});
