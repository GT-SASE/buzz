import { afterAll, afterEach, describe, expect, it } from "bun:test";

import { createBackendClient } from "../../packages/contract/src/client";
import { AnnouncementService } from "../../packages/contract/src/gen/buzz/v1/announcement_pb";
import { HeadshotService } from "../../packages/contract/src/gen/buzz/v1/headshot_pb";

// A stand-in for the Go service: it records each body and answers with the JSON
// the Go handlers write (protojson: camelCase, bytes as base64, a zero value
// and an unset message left out, a Timestamp as RFC 3339).
const bodies: Record<string, unknown> = {};
let reply: unknown = {};
const server = Bun.serve({
  port: 0,
  async fetch(req) {
    bodies[new URL(req.url).pathname] = await req.json();
    return Response.json(reply);
  },
});
afterAll(() => server.stop(true));
afterEach(() => {
  reply = {};
});

const options = {
  baseUrl: server.url.origin,
  internalSecret: "s".repeat(32),
};

describe("AnnouncementService", () => {
  it("sends the banner as the form holds it and reads the version back", async () => {
    reply = { updatedAt: "2026-11-20T12:00:00Z" };
    const client = createBackendClient(AnnouncementService, options);

    const saved = await client.set({
      enabled: true,
      message: "Spring kickoff is Thursday.",
      linkLabel: "See the calendar",
      linkHref: "/events",
    });

    expect(bodies["/rpc/buzz.v1.AnnouncementService/Set"]).toEqual({
      enabled: true,
      message: "Spring kickoff is Thursday.",
      linkLabel: "See the calendar",
      linkHref: "/events",
    });
    expect(Number(saved.updatedAt!.seconds) * 1000).toBe(
      Date.parse("2026-11-20T12:00:00Z"),
    );
  });

  it("reads a banner that was never saved as off and empty, with no version", async () => {
    const client = createBackendClient(AnnouncementService, options);

    // Go writes `{}` for it: every field is a zero value or unset.
    const got = await client.get({});

    expect(got).toMatchObject({
      enabled: false,
      message: "",
      linkLabel: "",
      linkHref: "",
    });
    expect(got.updatedAt).toBeUndefined();
  });
});

describe("HeadshotService", () => {
  it("reads a seat holder's roles and photo, and a member with no seat as neither", async () => {
    const client = createBackendClient(HeadshotService, options);

    reply = { roles: ["Chair", "Treasurer"], photo: "/board/photo/u1?v=abc" };
    const seated = await client.mine({});
    expect(seated.roles).toEqual(["Chair", "Treasurer"]);
    expect(seated.photo).toBe("/board/photo/u1?v=abc");

    // Go writes `{}`: no roles, and the optional photo unset.
    reply = {};
    const bystander = await client.mine({});
    expect(bystander.roles).toEqual([]);
    expect(bystander.photo).toBeUndefined();
  });

  it("reads the board's seats for the takedown list", async () => {
    reply = {
      seats: [{ userId: "u1", name: "Ada", role: "Chair", hasPhoto: true }],
    };
    const client = createBackendClient(HeadshotService, options);

    const { seats } = await client.seats({});

    expect(seats).toHaveLength(1);
    expect(seats[0]).toMatchObject({
      userId: "u1",
      name: "Ada",
      role: "Chair",
      hasPhoto: true,
    });
  });

  it("sends a takedown by member id", async () => {
    reply = { userId: "u1" };
    const client = createBackendClient(HeadshotService, options);

    const removed = await client.remove({ userId: "u1" });

    expect(bodies["/rpc/buzz.v1.HeadshotService/Remove"]).toEqual({
      userId: "u1",
    });
    expect(removed.userId).toBe("u1");
  });

  it("reserves an upload with an empty request, before the bytes go", async () => {
    const client = createBackendClient(HeadshotService, options);

    await client.reserveUpload({});

    expect(bodies["/rpc/buzz.v1.HeadshotService/ReserveUpload"]).toEqual({});
  });

  it("sends the photo's bytes as base64 and reads the version", async () => {
    reply = { version: "c56630f0dbdc4969465d44ac9e13e577" };
    const client = createBackendClient(HeadshotService, options);
    const webp = new TextEncoder().encode("RIFF\0\0\0\0WEBPabc");

    const res = await client.upload({ photo: webp });

    expect(bodies["/rpc/buzz.v1.HeadshotService/Upload"]).toEqual({
      photo: Buffer.from(webp).toString("base64"),
    });
    expect(res.version).toBe("c56630f0dbdc4969465d44ac9e13e577");
  });
});
