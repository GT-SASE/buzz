import { Code, ConnectError } from "@connectrpc/connect";
import { beforeEach, describe, expect, it, mock } from "bun:test";

const calls: unknown[][] = [];
let refusal: Error | undefined;

mock.module("server-only", () => ({}));
mock.module("next/cache", () => ({
  unstable_cache: (fn: unknown) => fn,
  updateTag: (...args: unknown[]) => calls.push(["tag", ...args]),
  revalidatePath: (...args: unknown[]) => calls.push(["path", ...args]),
}));
mock.module("../../packages/auth/src/index.ts", () => ({
  signOut: async (options: unknown) => {
    calls.push(["signOut", options]);
  },
}));
mock.module("../../sites/web/src/app/portal/_lib/session.ts", () => ({
  requireSession: async (from: string) => {
    calls.push(["session", from]);
  },
}));
mock.module("../../sites/web/src/rpc/server.ts", () => ({
  load: async (_: unknown, input: unknown) => {
    calls.push(["removeSelf", input]);
    if (refusal) throw refusal;
  },
}));

const { BOARD_TAG } = await import("../../sites/web/src/data/board");
const { removeOwnAccount } =
  await import("../../sites/web/src/app/portal/(member)/settings/remove-own-account");

const typed = (confirm: string) => {
  const form = new FormData();
  form.set("confirm", confirm);
  return form;
};

beforeEach(() => {
  calls.length = 0;
  refusal = undefined;
});

describe("removeOwnAccount", () => {
  it("removes through Go, drops the public board's cache, then signs out", async () => {
    await removeOwnAccount(null, typed("REMOVE"));

    expect(calls).toEqual([
      ["session", "/portal/settings"],
      ["removeSelf", { confirm: "REMOVE" }],
      ["tag", BOARD_TAG],
      ["path", "/board"],
      ["path", "/"],
      ["signOut", { redirectTo: "/" }],
    ]);
  });

  it("shows why Go refused, and keeps the member signed in", async () => {
    refusal = new ConnectError(
      "Voting is open. Try again after it closes.",
      Code.FailedPrecondition,
    );

    expect(await removeOwnAccount(null, typed("REMOVE"))).toBe(
      "Voting is open. Try again after it closes.",
    );
    expect(calls).toEqual([
      ["session", "/portal/settings"],
      ["removeSelf", { confirm: "REMOVE" }],
    ]);
  });
});
