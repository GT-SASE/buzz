import { beforeEach, describe, expect, it, mock } from "bun:test";

const calls: unknown[][] = [];

mock.module("server-only", () => ({}));
mock.module("next/cache", () => ({
  unstable_cache: (fn: unknown) => fn,
  updateTag: (...args: unknown[]) => calls.push(["tag", ...args]),
  revalidatePath: (...args: unknown[]) => calls.push(["path", ...args]),
}));

mock.module("../../sites/web/src/app/portal/_lib/session.ts", () => ({
  requireSession: async (from: string) => {
    calls.push(["session", from]);
    return { user: { role: "MEMBER" } };
  },
}));

let seats: string[] | Error = ["President"];
mock.module("../../sites/web/src/rpc/server.ts", () => ({
  load: async () => {
    calls.push(["mine"]);
    if (seats instanceof Error) throw seats;
    return { roles: seats };
  },
}));

const { BOARD_TAG } = await import("../../sites/web/src/data/board");
const { refreshBoard } =
  await import("../../sites/web/src/app/portal/(member)/settings/refresh-board");

beforeEach(() => {
  calls.length = 0;
  seats = ["President"];
});

describe("refreshBoard", () => {
  it("expires the board for a member who holds a seat", async () => {
    await refreshBoard();

    expect(calls).toEqual([
      ["session", "/portal/settings"],
      ["mine"],
      ["tag", BOARD_TAG],
      ["path", "/board"],
      ["path", "/"],
    ]);
  });

  it("does nothing, without throwing, for a signed-in member with no seat", async () => {
    seats = [];

    await refreshBoard();

    expect(calls.filter(([kind]) => kind === "tag" || kind === "path")).toEqual(
      [],
    );
  });

  it("does nothing, without throwing, when Go cannot say", async () => {
    seats = new Error("unavailable");

    await refreshBoard();

    expect(calls.filter(([kind]) => kind === "tag" || kind === "path")).toEqual(
      [],
    );
  });
});
