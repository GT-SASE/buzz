import { describe, expect, it } from "bun:test";
import type { DescService } from "@bufbuild/protobuf";

import { ALLOWED, ROUTE_ONLY } from "~/rpc/services";

// The services the browser has no way to: `Whoami` is for the Go service's own
// checks, and Auth.js's session answers the same question in the browser; and
// PublicService has a mount of its own, /api/public, which asks for no session.
const LEFT_OUT = new Set(["buzz.v1.AuthService", "buzz.v1.PublicService"]);

const generated = [
  ...new Bun.Glob("*_pb.ts").scanSync("packages/contract/src/gen/buzz/v1"),
];

async function contract(): Promise<DescService[]> {
  const services: DescService[] = [];
  for (const file of generated) {
    const exports = (await import(
      `../../packages/contract/src/gen/buzz/v1/${file}`
    )) as Record<string, { kind?: string } | undefined>;
    for (const value of Object.values(exports)) {
      if (value?.kind === "service") services.push(value as DescService);
    }
  }
  return services;
}

describe("the services the proxy may name", () => {
  it("are every service in the contract, less the ones named as left out", async () => {
    const wanted = (await contract())
      .map((service) => service.typeName)
      .filter((name) => !LEFT_OUT.has(name))
      .sort();
    expect([...ALLOWED.keys()].sort()).toEqual(wanted);
  });

  it("hold the unary methods of a service, and never one only an upload route calls", async () => {
    for (const service of await contract()) {
      const allowed = ALLOWED.get(service.typeName);
      if (!allowed) continue;
      const wanted = service.methods
        .filter((m) => m.methodKind === "unary")
        .map((m) => m.name)
        .filter((name) => !ROUTE_ONLY.has(`${service.typeName}/${name}`));
      expect([...allowed]).toEqual(wanted);
    }
  });

  it("name only methods that exist, so a rename cannot leave one forwardable", async () => {
    const methods = new Set(
      (await contract()).flatMap((service) =>
        service.methods.map((method) => `${service.typeName}/${method.name}`),
      ),
    );
    for (const path of ROUTE_ONLY) expect(methods.has(path)).toBe(true);
  });
});
