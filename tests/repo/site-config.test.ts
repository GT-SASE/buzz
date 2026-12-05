import { readFileSync } from "node:fs";
import { describe, expect, it } from "bun:test";

import { CHAPTER_ZONE } from "../../sites/web/src/lib/event-time";

const tracked = Bun.spawnSync(["git", "ls-files", "-z"], { stdout: "pipe" })
  .stdout.toString()
  .split("\0")
  .filter(Boolean);

describe("site config", () => {
  // The origin is SITE_URL (sites/web/public-config.ts, internal/siteurl in Go,
  // scripts/site-url.mjs). Tests keep their own fixtures, and so do docs.
  it("is not written into source", () => {
    const offenders = tracked
      .filter((file) => /\.(?:ts|tsx|mjs|go)$/.test(file))
      .filter(
        (file) => !/(?:^|\/)(?:tests|docs|testdata)\/|_test\.go$/.test(file),
      )
      .filter((file) =>
        readFileSync(file, "utf8").includes("buzzsase.vercel.app"),
      );
    expect(offenders).toEqual([]);
  });

  it("has one chapter time zone in the web app, the scripts and Go", () => {
    const go = readFileSync("sites/backend/internal/terms/terms.go", "utf8");
    expect(/time\.LoadLocation\("([^"]+)"\)/.exec(go)?.[1]).toBe(CHAPTER_ZONE);

    const offenders = tracked
      .filter((file) =>
        /^(?:sites\/web\/src|scripts)\/.*\.(?:ts|tsx|mjs)$/.test(file),
      )
      .filter((file) => file !== "sites/web/src/lib/event-time.ts")
      .filter((file) => readFileSync(file, "utf8").includes(CHAPTER_ZONE));
    expect(offenders).toEqual([]);
  });
});
