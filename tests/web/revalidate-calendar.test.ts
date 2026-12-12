import { beforeEach, describe, expect, it, mock } from "bun:test";

const tags: unknown[][] = [];
const staleTags: unknown[][] = [];
const paths: unknown[][] = [];
let officer = true;

mock.module("server-only", () => ({}));
mock.module("next/cache", () => ({
  unstable_cache: <T extends (...args: never[]) => unknown>(fn: T) => fn,
  // A stale-while-revalidate tag would show the next visitor the old page.
  revalidateTag: (...args: unknown[]) => staleTags.push(args),
  updateTag: (...args: unknown[]) => tags.push(args),
  revalidatePath: (...args: unknown[]) => paths.push(args),
}));
mock.module("../../sites/web/src/app/portal/_lib/session", () => ({
  requireOfficer: async () => {
    if (!officer) throw new Error("NEXT_REDIRECT");
  },
}));

const { revalidatePublicCalendar } =
  await import("../../sites/web/src/app/portal/(member)/admin/revalidate-calendar");
const { CHAPTER_EVENTS_TAG } =
  await import("../../sites/web/src/data/chapter-events");

beforeEach(() => {
  tags.length = 0;
  staleTags.length = 0;
  paths.length = 0;
  officer = true;
});

describe("revalidatePublicCalendar", () => {
  it("expires the calendar tag every public event page is built from, with no stale copy served", async () => {
    await revalidatePublicCalendar();
    expect(tags).toEqual([[CHAPTER_EVENTS_TAG]]);
    expect(staleTags).toEqual([]);
  });

  it("refreshes the pages people check right after saving, and the sitemap", async () => {
    await revalidatePublicCalendar();
    expect(paths.map(([path]) => path)).toEqual([
      "/",
      "/events",
      "/sitemap.xml",
    ]);
  });

  it("does nothing for someone who is not an officer", async () => {
    officer = false;
    await expect(revalidatePublicCalendar()).rejects.toThrow("NEXT_REDIRECT");
    expect(tags).toEqual([]);
    expect(staleTags).toEqual([]);
    expect(paths).toEqual([]);
  });
});
