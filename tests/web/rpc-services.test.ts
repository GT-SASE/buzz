import { describe, expect, it } from "bun:test";
import type { DescService } from "@bufbuild/protobuf";

import { ALLOWED } from "~/rpc/services";

// The one service the browser has no way to: `Whoami` is kept for the parity
// harness, and Auth.js's session answers the same question in the browser.
const LEFT_OUT = new Set(["buzz.v1.AuthService"]);

const generated = [
  ...new Bun.Glob("*_pb.ts").scanSync("packages/contract/src/gen/buzz/v1"),
];

describe("the services the browser may call", () => {
  it("are every service in the contract, less the ones named as left out", async () => {
    const services: DescService[] = [];
    for (const file of generated) {
      const exports = (await import(
        `../../packages/contract/src/gen/buzz/v1/${file}`
      )) as Record<string, { kind?: string } | undefined>;
      for (const value of Object.values(exports)) {
        if (value?.kind === "service") services.push(value as DescService);
      }
    }
    expect(services.length).toBeGreaterThan(10);

    const wanted = services
      .map((service) => service.typeName)
      .filter((name) => !LEFT_OUT.has(name))
      .sort();
    expect([...ALLOWED.keys()].sort()).toEqual(wanted);
  });

  it("have a method each, none of them streaming", async () => {
    for (const methods of ALLOWED.values()) {
      expect(methods.size).toBeGreaterThan(0);
    }
    for (const file of generated) {
      const exports = (await import(
        `../../packages/contract/src/gen/buzz/v1/${file}`
      )) as Record<string, DescService | undefined>;
      for (const service of Object.values(exports)) {
        if (service?.kind !== "service" || !ALLOWED.has(service.typeName))
          continue;
        const unary = service.methods.filter((m) => m.methodKind === "unary");
        expect(unary.length).toBe(service.methods.length);
        expect(ALLOWED.get(service.typeName)).toEqual(
          new Set(unary.map((m) => m.name)),
        );
      }
    }
  });
});
