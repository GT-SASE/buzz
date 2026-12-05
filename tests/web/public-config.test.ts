import { describe, expect, it } from "bun:test";

import {
  resolveSiteUrl,
  resolveUptimeUrl,
} from "../../sites/web/public-config";
import { site } from "../../sites/web/src/data/site";

const production = "chapter.example.edu";

describe("the site origin", () => {
  it("is SITE_URL when set, without a trailing slash", () => {
    expect(
      resolveSiteUrl({
        SITE_URL: "https://site.example/",
        VERCEL_PROJECT_PRODUCTION_URL: production,
      }),
    ).toBe("https://site.example");
  });

  it("is Vercel's production domain on production and on a preview", () => {
    for (const VERCEL_ENV of ["production", "preview"]) {
      expect(
        resolveSiteUrl({
          VERCEL_ENV,
          VERCEL_PROJECT_PRODUCTION_URL: production,
          VERCEL_URL: "buzz-abc123-team.vercel.app",
        }),
      ).toBe(`https://${production}`);
    }
  });

  it("ignores a blank SITE_URL", () => {
    expect(
      resolveSiteUrl({
        SITE_URL: "  ",
        VERCEL_PROJECT_PRODUCTION_URL: production,
      }),
    ).toBe(`https://${production}`);
  });

  it("is the dev server outside Vercel", () => {
    expect(resolveSiteUrl({})).toBe("http://localhost:3000");
    expect(resolveSiteUrl({ VERCEL_ENV: "development" })).toBe(
      "http://localhost:3000",
    );
  });

  it("stops a deploy that has no origin instead of printing localhost", () => {
    for (const VERCEL_ENV of ["production", "preview"]) {
      expect(() => resolveSiteUrl({ VERCEL_ENV })).toThrow("SITE_URL");
    }
  });

  it("stops a deploy that shows only VERCEL=1, with VERCEL_ENV hidden", () => {
    expect(() => resolveSiteUrl({ VERCEL: "1" })).toThrow("SITE_URL");
    expect(
      resolveSiteUrl({ VERCEL: "1", SITE_URL: "https://site.example" }),
    ).toBe("https://site.example");
  });

  it("is the dev server under `vercel dev`, whatever else it sets", () => {
    expect(resolveSiteUrl({ VERCEL: "1", VERCEL_ENV: "development" })).toBe(
      "http://localhost:3000",
    );
  });

  it("is https with no trailing slash on Vercel", () => {
    const url = resolveSiteUrl({ VERCEL_PROJECT_PRODUCTION_URL: production });
    expect(url.startsWith("https://")).toBe(true);
    expect(url.endsWith("/")).toBe(false);
  });
});

describe("the uptime URL", () => {
  it("is NEXT_PUBLIC_UPTIME_URL when set", () => {
    expect(
      resolveUptimeUrl({
        NEXT_PUBLIC_UPTIME_URL: "https://status.example/up.json",
        VERCEL_GIT_REPO_OWNER: "o",
        VERCEL_GIT_REPO_SLUG: "r",
      }),
    ).toBe("https://status.example/up.json");
  });

  it("is the uptime-data branch of the repository Vercel built", () => {
    expect(
      resolveUptimeUrl({
        VERCEL_GIT_REPO_OWNER: "owner",
        VERCEL_GIT_REPO_SLUG: "repo",
        GITHUB_REPOSITORY: "other/other",
      }),
    ).toBe(
      "https://raw.githubusercontent.com/owner/repo/uptime-data/uptime.json",
    );
  });

  it("is the uptime-data branch of the repository CI runs in", () => {
    expect(resolveUptimeUrl({ GITHUB_REPOSITORY: "owner/repo" })).toBe(
      "https://raw.githubusercontent.com/owner/repo/uptime-data/uptime.json",
    );
  });

  it("is nothing when no repository is named, as in a local checkout", () => {
    expect(resolveUptimeUrl({})).toBeUndefined();
    expect(
      resolveUptimeUrl({ VERCEL_GIT_REPO_OWNER: "owner" }),
    ).toBeUndefined();
  });
});

describe("the Auth.js redirect proxy", () => {
  it("is the site origin's /api/auth, which is what production pinned", async () => {
    const proxy = () => process.env.AUTH_REDIRECT_PROXY_URL;
    delete process.env.AUTH_REDIRECT_PROXY_URL;
    await import("../../packages/auth/src/index");
    expect(proxy()).toBe(`${site.url}/api/auth`);

    // On production and on every preview the origin is the production domain,
    // so a preview still sends Google the one registered callback.
    const origin = resolveSiteUrl({
      VERCEL_ENV: "preview",
      VERCEL_PROJECT_PRODUCTION_URL: "buzzsase.vercel.app",
    });
    expect(`${origin}/api/auth`).toBe("https://buzzsase.vercel.app/api/auth");
    // Importing next-auth is slow on a loaded machine, so the default 5 s is too short.
  }, 30_000);
});
