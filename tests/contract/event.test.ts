import { afterAll, afterEach, describe, expect, it } from "bun:test";

import { toLegacyResponse } from "../../packages/api/src/backend/legacy";
import { createBackendClient } from "../../packages/contract/src/client";
import { EventService } from "../../packages/contract/src/gen/buzz/v1/event_pb";

// A stand-in for the Go service: it records each body and answers with the JSON
// the Go handlers write (protojson: camelCase, a zero value and an unset message
// left out, an optional field written when it is set, even to 0, an enum by its
// full name, a Timestamp as RFC 3339).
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

const client = createBackendClient(EventService, {
  baseUrl: server.url.origin,
  internalSecret: "s".repeat(32),
});

/** What the facade hands the web: the answer in the shape the procedure had. */
async function answer<K extends keyof typeof EventService.method>(
  name: K,
  call: () => Promise<unknown>,
) {
  return toLegacyResponse(
    EventService.method[name].output,
    (await call()) as never,
  );
}

const STARTS = "2026-12-01T18:00:00Z";

describe("EventService through the facade", () => {
  it("answers peek with the event, or with null for a code that admits to nothing", async () => {
    reply = {
      event: {
        title: "GBM 4",
        startsAt: STARTS,
        pointsValue: 12,
        checkInOpen: true,
      },
    };
    expect(await answer("peek", () => client.peek({ code: "ABCD" }))).toEqual({
      title: "GBM 4",
      startsAt: new Date(STARTS),
      location: null,
      pointsValue: 12,
      checkInOpen: true,
    });

    reply = {};
    expect(
      await answer("peek", () => client.peek({ code: "ABCD" })),
    ).toBeNull();
  });

  it("answers myRsvps and myEvents with the array itself, empty when Go writes {}", async () => {
    reply = {};
    expect(
      await answer("myRsvps", () => client.myRsvps({ eventIds: ["a"] })),
    ).toEqual([]);
    expect(await answer("myEvents", () => client.myEvents({}))).toEqual([]);

    reply = { eventIds: ["a", "b"] };
    expect(
      await answer("myRsvps", () => client.myRsvps({ eventIds: ["a", "b"] })),
    ).toEqual(["a", "b"]);
  });

  it("sends the ids as the page asks, and no member", async () => {
    reply = {};
    await client.rsvpState({ eventIds: ["e1", "e2"] });
    expect(bodies["/rpc/buzz.v1.EventService/RsvpState"]).toEqual({
      eventIds: ["e1", "e2"],
    });
    await client.myStats({});
    expect(bodies["/rpc/buzz.v1.EventService/MyStats"]).toEqual({});
  });

  it("reads the officer list with an unset text as null, a series cadence in lower case and no key", async () => {
    reply = {
      events: [
        {
          id: "e1",
          title: "Dinner",
          startsAt: STARTS,
          pointsValue: 10,
          checkInEnabled: true,
          maxCheckIns: 0,
          attendees: 3,
          series: {
            seriesId: "s1",
            cadence: "EVENT_CADENCE_BIWEEKLY",
            position: 1,
          },
          opensAt: "2026-12-01T16:00:00Z",
        },
      ],
      total: 1,
    };
    const list = (await answer("listAll", () => client.listAll({}))) as {
      events: Record<string, unknown>[];
      total: number;
    };
    expect(list.total).toBe(1);
    expect(list.events[0]).toEqual({
      id: "e1",
      title: "Dinner",
      description: null,
      location: null,
      startsAt: new Date(STARTS),
      pointsValue: 10,
      checkInEnabled: true,
      // Set to 0 is a capacity of 0, not "uncapped".
      maxCheckIns: 0,
      archivedAt: null,
      attendees: 3,
      series: { seriesId: "s1", cadence: "biweekly", position: 1 },
      isPast: false,
      notYetOpen: false,
      opensAt: new Date("2026-12-01T16:00:00Z"),
    });
  });

  it("reads a door list with the method in lower case and a nameless member as null", async () => {
    reply = {
      event: { id: "e1", title: "Past", createdById: "o", startsAt: STARTS },
      roster: [
        {
          userId: "u1",
          email: "u1@gatech.edu",
          method: "EVENT_CHECK_IN_METHOD_MANUAL",
          pointsEarned: 5,
          checkedInAt: STARTS,
        },
      ],
      rosterTotal: 1,
    };
    const detail = (await answer("getById", () =>
      client.getById({ id: "e1" }),
    )) as Record<string, unknown>;
    expect(detail.roster).toEqual([
      {
        userId: "u1",
        name: null,
        email: "u1@gatech.edu",
        method: "manual",
        pointsEarned: 5,
        checkedInAt: new Date(STARTS),
      },
    ]);
    expect(detail.series).toBeNull();
    expect(detail.waitlist).toEqual([]);
    expect(detail.rsvps).toEqual([]);
    expect(detail.event).toMatchObject({
      archivedAt: null,
      updatedAt: null,
      maxCheckIns: null,
    });
  });

  it("reads a seat count of 0 as 0 and an uncapped event as null", async () => {
    reply = {
      events: [
        {
          id: "full",
          title: "Full",
          startsAt: STARTS,
          maxCheckIns: 2,
          seatsLeft: 0,
          waitlistPosition: 1,
          full: true,
        },
        { id: "open", title: "Open", startsAt: STARTS },
      ],
    };
    const events = (await answer("upcoming", () => client.upcoming({}))) as {
      id: string;
      seatsLeft: number | null;
      waitlistPosition: number | null;
      full: boolean;
      rsvpOpen: boolean;
      attendedAt: Date | null;
    }[];
    expect(events.map((e) => [e.id, e.seatsLeft, e.waitlistPosition])).toEqual([
      ["full", 0, 1],
      ["open", null, null],
    ]);
    expect(events[1]).toMatchObject({
      full: false,
      rsvpOpen: false,
      attendedAt: null,
    });
  });

  it("reads home without rsvpOpen on its events, and a new member's totals", async () => {
    reply = {
      upcoming: [{ id: "e", title: "E", startsAt: STARTS }],
      stats: { semester: {} },
    };
    const home = (await answer("home", () => client.home({}))) as {
      attended: unknown[];
      upcoming: Record<string, unknown>[];
      stats: Record<string, unknown>;
    };
    expect(home.attended).toEqual([]);
    expect(home.upcoming[0]).not.toHaveProperty("rsvpOpen");
    expect(home.stats).toEqual({
      totalEvents: 0,
      totalPoints: 0,
      memberSince: null,
      semester: { totalPoints: 0, totalEvents: 0 },
    });
  });

  it("reads the waiting and full events of rsvpState", async () => {
    reply = {
      going: ["a"],
      waitlisted: [{ eventId: "b", position: 2 }],
      full: ["c"],
    };
    expect(
      await answer("rsvpState", () => client.rsvpState({ eventIds: [] })),
    ).toEqual({
      going: ["a"],
      waitlisted: [{ eventId: "b", position: 2 }],
      full: ["c"],
    });
  });

  it("reads the export with its rows and whether it was cut off", async () => {
    reply = { truncated: true };
    expect(
      await answer("exportAttendance", () =>
        client.exportAttendance({ id: "e1" }),
      ),
    ).toEqual({ rows: [], truncated: true });
  });
});
