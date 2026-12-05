/**
 * Freezes what the two public image routes answer, for the Go port of them
 * (sites/backend/cmd/server/images.go). Each scenario runs the route handler
 * against a stubbed pool and records the status, the headers and the body into
 * sites/backend/cmd/server/testdata/image-routes.golden.json, which the Go test
 * replays against a real database. Run with UPDATE_GOLDEN=1 to rewrite it.
 */
import { readFileSync, writeFileSync } from "node:fs";
import { resolve } from "node:path";
import { beforeEach, describe, expect, it, mock } from "bun:test";

type Row = { bytes: string; etag: string; contentType: string };
type Scenario = {
  name: string;
  route: "page-image" | "board-photo";
  /** "error": every query of the pool rejects. */
  db: "ok" | "error";
  row: Row | null;
  /** The board-photo seat check: the id holds a seat, someone else does, no election is published, or reading the board fails. */
  seat: "held" | "not-held" | "no-election" | "error";
  ifNoneMatch: string | null;
};
type Answer = {
  status: number;
  headers: Record<string, string>;
  /** The body, base64 encoded; empty for no body. */
  body: string;
};

const ID = "img-1";
const RIFF = "UklGRgAAAABXRUJQ";
const webp: Row = { bytes: RIFF, etag: "e1", contentType: "image/webp" };

const defaults = {
  db: "ok",
  row: webp,
  seat: "held",
  ifNoneMatch: null,
} as const;

const scenarios: Scenario[] = [
  { name: "page image, found", route: "page-image", ...defaults },
  {
    name: "page image, stored type is served as stored (jpeg)",
    route: "page-image",
    ...defaults,
    row: { ...webp, contentType: "image/jpeg" },
  },
  {
    name: "page image, If-None-Match is the etag",
    route: "page-image",
    ...defaults,
    ifNoneMatch: '"e1"',
  },
  {
    name: "page image, If-None-Match lists the etag",
    route: "page-image",
    ...defaults,
    ifNoneMatch: '"zzz",   "e1" , "yyy"',
  },
  {
    name: "page image, If-None-Match is another etag",
    route: "page-image",
    ...defaults,
    ifNoneMatch: '"other"',
  },
  {
    name: "page image, If-None-Match is a weak etag",
    route: "page-image",
    ...defaults,
    ifNoneMatch: 'W/"e1"',
  },
  {
    name: "page image, If-None-Match is *",
    route: "page-image",
    ...defaults,
    ifNoneMatch: "*",
  },
  {
    name: "page image, If-None-Match has no quotes",
    route: "page-image",
    ...defaults,
    ifNoneMatch: "e1",
  },
  {
    name: "page image, no such id",
    route: "page-image",
    ...defaults,
    row: null,
  },
  {
    name: "page image, database error",
    route: "page-image",
    ...defaults,
    db: "error",
  },
  { name: "board photo, seated", route: "board-photo", ...defaults },
  {
    name: "board photo, stored type is served as stored (png)",
    route: "board-photo",
    ...defaults,
    row: { ...webp, contentType: "image/png" },
  },
  {
    name: "board photo, seated, If-None-Match is the etag",
    route: "board-photo",
    ...defaults,
    ifNoneMatch: '"e1"',
  },
  {
    name: "board photo, seated, If-None-Match is another etag",
    route: "board-photo",
    ...defaults,
    ifNoneMatch: '"other"',
  },
  {
    name: "board photo, stored but not seated",
    route: "board-photo",
    ...defaults,
    seat: "not-held",
  },
  {
    name: "board photo, not seated, If-None-Match is the etag",
    route: "board-photo",
    ...defaults,
    seat: "not-held",
    ifNoneMatch: '"e1"',
  },
  {
    name: "board photo, seated but nothing stored",
    route: "board-photo",
    ...defaults,
    row: null,
  },
  {
    name: "board photo, no election published",
    route: "board-photo",
    ...defaults,
    seat: "no-election",
  },
  {
    name: "board photo, reading the board fails",
    route: "board-photo",
    ...defaults,
    seat: "error",
  },
  {
    name: "board photo, database error",
    route: "board-photo",
    ...defaults,
    db: "error",
  },
];

let current: Scenario;
mock.module("server-only", () => ({}));
mock.module("@buzz/auth/db", () => ({
  pool: {
    query: () =>
      current.db === "error"
        ? Promise.reject(new Error("connection refused"))
        : Promise.resolve({ rows: current.row ? [current.row] : [] }),
  },
}));
mock.module("~/data/board-seats", () => ({
  boardFromResults: () => {
    switch (current.seat) {
      case "held":
        return Promise.resolve([{ role: "Chair", userId: ID }]);
      case "not-held":
        return Promise.resolve([{ role: "Chair", userId: "someone-else" }]);
      case "no-election":
        return Promise.resolve(null);
      case "error":
        return Promise.reject(
          new Error('relation "buzz_election" does not exist'),
        );
    }
  },
}));

const pageImage = await import("~/app/(marketing)/page-image/[id]/route");
const boardPhoto = await import("~/app/(marketing)/board/photo/[id]/route");

async function answer(scenario: Scenario): Promise<Answer> {
  current = scenario;
  const route = scenario.route === "page-image" ? pageImage : boardPhoto;
  const headers = new Headers();
  if (scenario.ifNoneMatch !== null) {
    headers.set("if-none-match", scenario.ifNoneMatch);
  }
  const res = await route.GET(
    new Request(`https://buzz.test/${scenario.route}/${ID}`, { headers }),
    { params: Promise.resolve({ id: ID }) },
  );
  return {
    status: res.status,
    headers: Object.fromEntries([...res.headers.entries()].sort()),
    body: Buffer.from(await res.arrayBuffer()).toString("base64"),
  };
}

const goldenPath = resolve(
  import.meta.dirname,
  "../../sites/backend/cmd/server/testdata/image-routes.golden.json",
);

describe("the image routes' answers, frozen for the Go port", () => {
  beforeEach(() => {
    current = scenarios[0]!;
  });

  it("matches the golden", async () => {
    const cases = [];
    for (const scenario of scenarios) {
      cases.push({ ...scenario, answer: await answer(scenario) });
    }
    const golden = {
      id: ID,
      source:
        "frozen from the Next route handlers board/photo/[id] and page-image/[id] at 798666db, by tests/web/image-routes-golden.test.ts",
      cases,
    };
    const text = `${JSON.stringify(golden, null, 2)}\n`;
    if (process.env.UPDATE_GOLDEN) {
      writeFileSync(goldenPath, text);
    }
    expect(readFileSync(goldenPath, "utf8")).toBe(text);
  });
});
