import { setSystemTime } from "bun:test";

import type { TsCall } from "../harness";

/**
 * The instant a parity build of the Go server reads as "now":
 * `parityNow` in `sites/backend/cmd/server/clock_parity.go`, which
 * `tests/parity/clock.test.ts` holds this to. A case whose figures depend on
 * the time seeds its rows around it and freezes TypeScript to it with
 * `viaRouterAt`. Session expiry does not move with it: the fixtures expire in
 * a day of the real clock, and Go reads the database's.
 */
export const PARITY_NOW = new Date("2026-04-01T15:00:00.000Z");

/** `PARITY_NOW` moved by `ms`, as an ISO string a seed can write. */
export const at = (ms: number) =>
  new Date(PARITY_NOW.getTime() + ms).toISOString();

export const HOUR = 3_600_000;
export const DAY = 24 * HOUR;

/** The procedure on the real router, with the clock at `PARITY_NOW`. */
export function viaRouterAt(path: string) {
  const [router = "", procedure = ""] = path.split(".");
  return async (call: TsCall) => {
    const procedures = call.caller as unknown as Record<
      string,
      Record<string, (input: unknown) => Promise<unknown>>
    >;
    setSystemTime(PARITY_NOW);
    try {
      return await procedures[router]![procedure]!(call.input);
    } finally {
      setSystemTime();
    }
  };
}
