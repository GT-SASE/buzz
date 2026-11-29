import { describe, expect, it } from "bun:test";

import { checkInCodeFor } from "../../packages/api/src/check-in-code";

/**
 * The same table as sites/backend/internal/checkincode/checkincode_test.go. The
 * Go service makes and checks these codes too, so a code shown by one backend is
 * accepted by the other. A change to the code's derivation fails here and there
 * together, never in one place.
 */
const VECTORS = [
  ["event-1", "ABCD2345", 1795561200000, "ABCD2345BMMFG2N8"],
  ["event-1", "ABCD2345", 1795561230000, "ABCD2345EAAMCTDZ"],
  ["event-2", "ABCD2345", 1795561200000, "ABCD2345F487C63N"],
  [
    "5b1c3e0a-7f4d-4a8e-9a53-0d2f6c1b9e77",
    "SASEGT26",
    1800037829999,
    "SASEGT26K4V3E7N5",
  ],
  [
    "5b1c3e0a-7f4d-4a8e-9a53-0d2f6c1b9e77",
    "SASEGT26",
    1800037830000,
    "SASEGT26FB9CX8ZK",
  ],
  ["e", "K", 0, "K7PQCHEKV"],
] as const;

describe("check-in code vectors shared with Go", () => {
  it("are the codes the TypeScript makes", () => {
    // tests/setup/env.ts sets AUTH_SECRET to the value the Go test uses.
    expect(process.env.AUTH_SECRET).toBe(
      "test-auth-secret-test-auth-secret-0123456789",
    );
    for (const [id, checkInCode, at, want] of VECTORS) {
      expect(checkInCodeFor({ id, checkInCode }, at)).toBe(want);
    }
  });
});
