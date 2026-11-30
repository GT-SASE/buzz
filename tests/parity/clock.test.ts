import { readFileSync } from "node:fs";
import { expect, it } from "bun:test";

import { PARITY_NOW } from "./cases/clock";

it("TypeScript freezes to the instant the Go parity build reads", () => {
  const go = readFileSync(
    new URL("../../sites/backend/cmd/server/clock_parity.go", import.meta.url),
    "utf8",
  );
  const [, y, mo, d, h, mi, s] =
    /time\.Date\((\d+), (\d+), (\d+), (\d+), (\d+), (\d+), 0, time\.UTC\)/.exec(
      go,
    )!;
  expect(new Date(Date.UTC(+y!, +mo! - 1, +d!, +h!, +mi!, +s!))).toEqual(
    PARITY_NOW,
  );
});
