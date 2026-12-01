import { describe, expect, it } from "bun:test";
import type { DescService } from "@bufbuild/protobuf";

import { allowlist, ALLOWED, ROUTE_ONLY } from "~/rpc/services";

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

describe("the services the browser may call", () => {
  it("are none until a page's PR opens one", () => {
    // Go's handlers are live on the deployed service and write to the real
    // database. Opening a service here is the deliberate step that follows its
    // router's flip to `GO`: change this line in that PR, and say so.
    expect(ALLOWED.size).toBe(0);
  });

  it("hold the unary methods of a service, and never one only an upload route calls", async () => {
    const services = await contract();
    expect(services.length).toBeGreaterThan(10);

    const everything = allowlist(services);
    for (const service of services) {
      const unary = service.methods.filter((m) => m.methodKind === "unary");
      const wanted = unary
        .map((m) => m.name)
        .filter((name) => !ROUTE_ONLY.has(`${service.typeName}/${name}`));
      expect(everything.get(service.typeName)).toEqual(new Set(wanted));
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
