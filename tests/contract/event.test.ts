import { afterAll, afterEach, describe, expect, it } from "bun:test";

import {
  fromLegacy,
  toLegacyResponse,
} from "../../packages/api/src/backend/legacy";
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

describe("EventService writes through the facade", () => {
  it("sends the form of a new event, with its repeat, as Go reads it: no null, a date as a timestamp, a cadence as its enum", async () => {
    reply = {};
    const input = fromLegacy(EventService.method.create.input, {
      title: "Dinner",
      description: undefined,
      location: "Klaus 1116",
      startsAt: new Date(STARTS),
      pointsValue: 10,
      maxCheckIns: null,
      repeat: {
        cadence: "biweekly",
        until: new Date("2027-01-01T00:00:00Z"),
      },
    });
    await client.create(input as never);
    expect(bodies["/rpc/buzz.v1.EventService/Create"]).toEqual({
      title: "Dinner",
      location: "Klaus 1116",
      startsAt: STARTS,
      pointsValue: 10,
      repeat: {
        cadence: "EVENT_CADENCE_BIWEEKLY",
        until: "2027-01-01T00:00:00Z",
      },
    });
  });

  it("sends an edit's scope as its enum, and leaves it out when the procedure's default applies", async () => {
    reply = {};
    for (const [scope, sent] of [
      ["future", "EVENT_SCOPE_FUTURE"],
      ["one", "EVENT_SCOPE_ONE"],
      [undefined, undefined],
    ] as const) {
      const input = fromLegacy(EventService.method.update.input, {
        id: "e1",
        title: "Dinner",
        startsAt: new Date(STARTS),
        pointsValue: 10,
        scope,
      });
      await client.update(input as never);
      expect(
        (bodies["/rpc/buzz.v1.EventService/Update"] as { scope?: string })
          .scope,
      ).toBe(sent);
    }
  });

  it("sends the switches of setCheckInEnabled and setArchived, even when they are false", async () => {
    reply = {};
    await client.setCheckInEnabled(
      fromLegacy(EventService.method.setCheckInEnabled.input, {
        id: "e1",
        enabled: false,
      }) as never,
    );
    expect(bodies["/rpc/buzz.v1.EventService/SetCheckInEnabled"]).toEqual({
      id: "e1",
      enabled: false,
    });
    await client.setArchived(
      fromLegacy(EventService.method.setArchived.input, {
        id: "e1",
        archived: false,
        scope: "future",
      }) as never,
    );
    expect(bodies["/rpc/buzz.v1.EventService/SetArchived"]).toEqual({
      id: "e1",
      archived: false,
      scope: "EVENT_SCOPE_FUTURE",
    });
  });

  it("reads a new event as the row of the table, with an unset text as null and how many were made", async () => {
    reply = {
      id: "e1",
      title: "Dinner",
      startsAt: STARTS,
      pointsValue: 10,
      checkInEnabled: true,
      createdById: "o",
      createdAt: STARTS,
      updatedAt: STARTS,
      occurrences: 4,
    };
    expect(
      await answer("create", () =>
        client.create({ title: "Dinner", pointsValue: 10 }),
      ),
    ).toEqual({
      id: "e1",
      title: "Dinner",
      description: null,
      location: null,
      startsAt: new Date(STARTS),
      pointsValue: 10,
      checkInEnabled: true,
      maxCheckIns: null,
      currentCheckIns: 0,
      archivedAt: null,
      createdById: "o",
      createdAt: new Date(STARTS),
      updatedAt: new Date(STARTS),
      occurrences: 4,
    });
  });

  it("reads an edit with the notice of what it sent, a channel in lower case, and what moved off the waitlist", async () => {
    reply = {
      id: "e1",
      title: "Dinner",
      startsAt: STARTS,
      createdById: "o",
      invites: { sent: 2, skipped: 1, channel: "NOTICE_CHANNEL_POSTED" },
      occurrences: 3,
      promoted: 1,
    };
    const edited = (await answer("update", () =>
      client.update({ id: "e1", title: "Dinner", pointsValue: 10 }),
    )) as Record<string, unknown>;
    expect(edited.invites).toEqual({
      sent: 2,
      failed: 0,
      skipped: 1,
      channel: "posted",
    });
    expect(edited.occurrences).toBe(3);
    expect(edited.promoted).toBe(1);
    // The stored key is not a field of any answer.
    expect(edited).not.toHaveProperty("checkInCode");

    // An edit that told nobody has the channel off, which Go writes.
    reply = {
      id: "e1",
      title: "Dinner",
      startsAt: STARTS,
      createdById: "o",
      invites: { channel: "NOTICE_CHANNEL_OFF" },
      occurrences: 1,
    };
    expect(
      (
        (await answer("update", () =>
          client.update({ id: "e1", title: "Dinner", pointsValue: 10 }),
        )) as { invites: unknown; promoted: number }
      ).invites,
    ).toEqual({ sent: 0, failed: 0, skipped: 0, channel: "off" });
  });

  it("reads setArchived with an unset archive time as null and setCheckInEnabled with its switch", async () => {
    reply = { id: "e1", occurrences: 2, invites: { sent: 3 } };
    expect(
      await answer("setArchived", () =>
        client.setArchived({ id: "e1", archived: false }),
      ),
    ).toEqual({
      id: "e1",
      archivedAt: null,
      occurrences: 2,
      invites: { sent: 3, failed: 0, skipped: 0, channel: null },
    });
    reply = { id: "e1" };
    expect(
      await answer("setCheckInEnabled", () =>
        client.setCheckInEnabled({ id: "e1", enabled: false }),
      ),
    ).toEqual({ id: "e1", checkInEnabled: false });
  });

  it("reads the code to present with its times as numbers, as the screen computes with them", async () => {
    reply = {
      code: "ABCD2345BMMFG2N8",
      windowEndsAt: 1795561230000,
      windowMs: 30000,
      serverNow: 1795561200123,
    };
    expect(
      await answer("presentCode", () => client.presentCode({ id: "e1" })),
    ).toEqual({
      code: "ABCD2345BMMFG2N8",
      windowEndsAt: 1795561230000,
      windowMs: 30000,
      serverNow: 1795561200123,
    });
  });

  it("sends the code of a check-in and the event of an RSVP or a cancel, and no member", async () => {
    reply = {};
    await client.checkIn({ code: "ABCD2345BMMFG2N8" });
    expect(bodies["/rpc/buzz.v1.EventService/CheckIn"]).toEqual({
      code: "ABCD2345BMMFG2N8",
    });
    await client.rsvp({ eventId: "e1" });
    expect(bodies["/rpc/buzz.v1.EventService/Rsvp"]).toEqual({
      eventId: "e1",
    });
    await client.cancelRsvp({ eventId: "e1" });
    expect(bodies["/rpc/buzz.v1.EventService/CancelRsvp"]).toEqual({
      eventId: "e1",
    });
  });

  it("reads a check-in with its points and totals as numbers, 0 where Go leaves them out", async () => {
    reply = {
      eventTitle: "GBM 4",
      pointsEarned: 10,
      totalPoints: 30,
      totalEvents: 3,
    };
    expect(
      await answer("checkIn", () => client.checkIn({ code: "ABCD" })),
    ).toEqual({
      eventTitle: "GBM 4",
      pointsEarned: 10,
      totalPoints: 30,
      totalEvents: 3,
    });
    // An event worth nothing, and a first check-in worth nothing.
    reply = { eventTitle: "Social", totalEvents: 1 };
    expect(
      await answer("checkIn", () => client.checkIn({ code: "ABCD" })),
    ).toEqual({
      eventTitle: "Social",
      pointsEarned: 0,
      totalPoints: 0,
      totalEvents: 1,
    });
  });

  it("reads an RSVP with a seat as no place in line, one in line with its place, and a cancel with its flags", async () => {
    reply = { eventId: "e1", rsvped: true, invited: true };
    expect(await answer("rsvp", () => client.rsvp({ eventId: "e1" }))).toEqual({
      eventId: "e1",
      rsvped: true,
      waitlisted: false,
      waitlistPosition: null,
      invited: true,
    });
    reply = { eventId: "e1", waitlisted: true, waitlistPosition: 2 };
    expect(await answer("rsvp", () => client.rsvp({ eventId: "e1" }))).toEqual({
      eventId: "e1",
      rsvped: false,
      waitlisted: true,
      waitlistPosition: 2,
      invited: false,
    });
    reply = { eventId: "e1", uninvited: true };
    expect(
      await answer("cancelRsvp", () => client.cancelRsvp({ eventId: "e1" })),
    ).toEqual({ eventId: "e1", rsvped: false, uninvited: true });
    reply = { eventId: "e1" };
    expect(
      await answer("cancelRsvp", () => client.cancelRsvp({ eventId: "e1" })),
    ).toEqual({ eventId: "e1", rsvped: false, uninvited: false });
  });

  it("reads the member of a manual check-in, null for a name nobody has, and removeCheckIn's success", async () => {
    reply = { email: "bob@gatech.edu" };
    expect(
      await answer("manualCheckIn", () =>
        client.manualCheckIn({ eventId: "e1", email: "bob@gatech.edu" }),
      ),
    ).toEqual({ name: null, email: "bob@gatech.edu" });
    reply = { success: true };
    expect(
      await answer("removeCheckIn", () =>
        client.removeCheckIn({ eventId: "e1", userId: "u1" }),
      ),
    ).toEqual({ success: true });
    reply = { id: "e1" };
    expect(
      await answer("regenerateCode", () => client.regenerateCode({ id: "e1" })),
    ).toEqual({ id: "e1" });
  });
});
