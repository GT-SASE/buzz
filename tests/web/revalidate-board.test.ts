import { beforeEach, describe, expect, it, mock } from "bun:test";

const calls: unknown[][] = [];

mock.module("server-only", () => ({}));
mock.module("next/cache", () => ({
  unstable_cache: (fn: unknown) => fn,
  // `revalidateTag(tag, "max")` serves the old copy to the next visitor, so it
  // gets its own kind and no expectation below accepts it.
  revalidateTag: (...args: unknown[]) => calls.push(["staleTag", ...args]),
  updateTag: (...args: unknown[]) => calls.push(["tag", ...args]),
  revalidatePath: (...args: unknown[]) => calls.push(["path", ...args]),
}));

let officer = true;
mock.module("../../sites/web/src/app/portal/_lib/session.ts", () => ({
  requireOfficer: async (from: string) => {
    calls.push(["officer", from]);
    if (!officer) throw new Error("NEXT_REDIRECT");
    return { user: { role: "ADMIN" } };
  },
}));

const { BOARD_TAG } = await import("../../sites/web/src/data/board");
const { revalidateBoard } =
  await import("../../sites/web/src/app/portal/(member)/admin/elections/revalidate-board");

beforeEach(() => {
  calls.length = 0;
  officer = true;
});

describe("revalidateBoard", () => {
  it("expires the board at once, then the pages that list it", async () => {
    await revalidateBoard();

    expect(calls).toEqual([
      ["officer", "/portal/admin"],
      ["tag", BOARD_TAG],
      ["path", "/board"],
      ["path", "/"],
    ]);
  });

  it("revalidates nothing for a caller who is not an officer", async () => {
    officer = false;

    await expect(revalidateBoard()).rejects.toThrow("NEXT_REDIRECT");
    expect(calls.filter(([kind]) => kind !== "officer")).toEqual([]);
  });
});
