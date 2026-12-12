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

const { COMMITTEE_RECRUITING_TAG } =
  await import("../../sites/web/src/data/committee-recruiting");
const { revalidateCommitteeRecruiting } =
  await import("../../sites/web/src/app/portal/(member)/admin/committees/revalidate-recruiting");

beforeEach(() => {
  calls.length = 0;
  officer = true;
});

describe("revalidateCommitteeRecruiting", () => {
  it("expires the cycle at once, then the pages that show it", async () => {
    await revalidateCommitteeRecruiting();

    expect(calls).toEqual([
      ["officer", "/portal/admin/committees"],
      ["tag", COMMITTEE_RECRUITING_TAG],
      ["path", "/join"],
      ["path", "/website-team"],
      ["path", "/portal"],
    ]);
  });

  it("revalidates nothing for a caller who is not an officer", async () => {
    officer = false;

    await expect(revalidateCommitteeRecruiting()).rejects.toThrow(
      "NEXT_REDIRECT",
    );
    expect(calls.filter(([kind]) => kind !== "officer")).toEqual([]);
  });
});
