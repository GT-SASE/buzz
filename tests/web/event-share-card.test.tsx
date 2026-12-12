import { beforeEach, describe, expect, it, mock } from "bun:test";

import type { PublicEvent } from "../../sites/web/src/data/chapter-events";
import { site } from "../../sites/web/src/data/site";

let stored: PublicEvent;

const event = (modifiedAt: string): PublicEvent => ({
  id: "gbm",
  title: "GBM",
  description: null,
  location: "Klaus 1456",
  startsAt: new Date("2026-12-14T23:00:00Z"),
  displayDate: "Dec 14, 2026, 6:00 PM",
  reminder: false,
  modifiedAt: new Date(modifiedAt),
});

mock.module("server-only", () => ({}));
mock.module("next/navigation", () => ({ notFound: () => undefined }));
mock.module("../../sites/web/src/data/chapter-events", () => ({
  getChapterEvent: async () => stored,
  getChapterEvents: async () => ({ upcoming: [stored], past: [] }),
}));

const { generateMetadata } =
  await import("../../sites/web/src/app/(marketing)/events/[id]/page");

/** The share image a crawler is told to fetch for the event. */
async function shareImage() {
  const meta = await generateMetadata({
    params: Promise.resolve({ id: "gbm" }),
  });
  const images = meta.openGraph?.images;
  const first = Array.isArray(images) ? images[0] : images;
  return first && typeof first === "object" && "url" in first
    ? String(first.url)
    : undefined;
}

beforeEach(() => {
  stored = event("2026-12-10T15:00:00Z");
});

describe("an event page's share image", () => {
  it("is the event's card, versioned by the last edit", async () => {
    expect(await shareImage()).toBe(
      `${site.url}/events/gbm/card?v=${stored.modifiedAt.getTime()}`,
    );
  });

  it("changes address when an officer edits the event", async () => {
    const before = await shareImage();
    stored = event("2026-12-10T15:05:00Z");

    expect(await shareImage()).not.toBe(before);
  });

  it("keeps its address while the event is untouched, so a preview stays cached", async () => {
    expect(await shareImage()).toBe(await shareImage());
  });
});
