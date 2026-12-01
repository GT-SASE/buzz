import { describe, expect, it, mock } from "bun:test";
import type { DescService } from "@bufbuild/protobuf";

// The facade's `SERVICES` imports the db and tRPC; nothing here calls them.
mock.module("../../packages/auth/src/index.ts", () => ({
  auth: () => Promise.resolve(null),
  handlers: {},
  signIn: () => Promise.resolve(undefined),
  signOut: () => Promise.resolve(undefined),
}));

const { ALLOWED, ROUTE_ONLY } = await import("~/rpc/services");
const { SERVICES } = await import("../../packages/api/src/backend/forward");

// The one service the browser has no way to: `Whoami` is kept for the parity
// harness, and Auth.js's session answers the same question in the browser.
const LEFT_OUT = new Set(["buzz.v1.AuthService"]);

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
      expect([...allowed.keys()]).toEqual(wanted);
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

  it("give each method the tRPC path the facade routes it by, which is what GO lists", () => {
    const routers = new Map(
      Object.entries(SERVICES).map(([router, service]) => [
        service.typeName,
        { router, service },
      ]),
    );
    for (const [typeName, methods] of ALLOWED) {
      const known = routers.get(typeName);
      expect(known, typeName).toBeDefined();
      for (const [name, path] of methods) {
        const [router = "", procedure = ""] = path.split(".");
        expect(router).toBe(known?.router ?? "");
        expect(known?.service.method[procedure]?.name).toBe(name);
      }
    }
  });
});
