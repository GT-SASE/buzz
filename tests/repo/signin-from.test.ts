import { readFileSync } from "node:fs";
import { describe, expect, it } from "bun:test";

import { safeRedirectPath } from "~/app/portal/_lib/paths";

type Rewrite = { source: string; destination: { service: string } };

const { rewrites } = Bun.TOML.parse(readFileSync("vercel.toml", "utf8")) as {
  rewrites: Rewrite[];
};

/**
 * Every address vercel.toml sends to the Go backend is not a page, so the
 * sign-in `from` must never lead there: it is followed without a click, which
 * would run a backend route as a same-origin request. `safeRedirectPath` keeps
 * its own list of those addresses; a rewrite added without updating it fails
 * here.
 */
describe("sign-in `from` and the backend rewrites", () => {
  const backend = rewrites.filter(
    (rewrite) => rewrite.destination.service === "backend",
  );

  it("finds the backend rewrites", () => {
    expect(backend.length).toBeGreaterThan(0);
  });

  for (const { source } of backend) {
    it(`refuses ${source}`, () => {
      // Only literal text and `(.*)` groups: another syntax needs a real
      // path-to-regexp, so it fails here instead of being read wrongly.
      expect(source).toMatch(/^(?:[\w/.-]|\(\.\*\))*$/);
      const path = source.replaceAll("(.*)", "x");
      expect(
        new RegExp(`^${source}$`).test(path),
        "a path the source matches",
      ).toBe(true);
      expect(safeRedirectPath(path)).toBe("/portal");
      expect(safeRedirectPath(`${path}?rsvp=1`)).toBe("/portal");
    });
  }
});
