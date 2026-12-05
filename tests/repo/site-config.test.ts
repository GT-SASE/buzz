import { readFileSync } from "node:fs";
import { describe, expect, it } from "bun:test";

import { CHAPTER_ZONE } from "../../sites/web/src/lib/event-time";

/** Tracked files under `paths` that hold `needle`, found by one git process. */
function filesWith(needle: string, ...paths: string[]) {
  const { stdout } = Bun.spawnSync(
    ["git", "grep", "-lF", "-z", needle, "--", ...paths],
    { stdout: "pipe" },
  );
  return stdout.toString().split("\0").filter(Boolean);
}

describe("site config", () => {
  // The origin is SITE_URL (sites/web/public-config.ts, internal/siteurl in Go,
  // scripts/site-url.mjs). Tests keep their own fixtures, and so do docs.
  it("is not written into source", () => {
    const offenders = filesWith(
      "buzzsase.vercel.app",
      "*.ts",
      "*.tsx",
      "*.mjs",
      "*.go",
    ).filter(
      (file) => !/(?:^|\/)(?:tests|docs|testdata)\/|_test\.go$/.test(file),
    );
    expect(offenders).toEqual([]);
  });

  it("has one chapter time zone in the web app, the scripts and Go", () => {
    const go = readFileSync("sites/backend/internal/terms/terms.go", "utf8");
    expect(/time\.LoadLocation\("([^"]+)"\)/.exec(go)?.[1]).toBe(CHAPTER_ZONE);

    const offenders = filesWith(
      CHAPTER_ZONE,
      "sites/web/src/*.ts",
      "sites/web/src/*.tsx",
      "scripts/*.mjs",
    ).filter((file) => file !== "sites/web/src/lib/event-time.ts");
    expect(offenders).toEqual([]);
  });
});
