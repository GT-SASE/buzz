import { create } from "@bufbuild/protobuf";
import { ListValueSchema, timestampFromDate } from "@bufbuild/protobuf/wkt";
import { describe, expect, it } from "bun:test";

import {
  CandidateStatus,
  ElectionPhase,
  ElectionServiceCurrentResponseSchema,
  ElectionServiceListResponseSchema,
} from "../../packages/contract/src/gen/buzz/v1/election_pb";
import {
  EventCadence,
  EventCheckInMethod,
  EventScope,
  EventServiceGetByIdResponseSchema,
  EventServiceUpcomingResponseSchema,
} from "../../packages/contract/src/gen/buzz/v1/event_pb";
import {
  closesAtField,
  currentElections,
  adminElections,
  opensAtField,
  phaseEnum,
  tallyRows,
} from "../../sites/web/src/rpc/elections";
import {
  cadenceEnum,
  dateOf,
  doorIsShut,
  eventDetail,
  eventFields,
  peekedEvent,
  scopeEnum,
  timestampOrUnset,
  upcomingEvents,
} from "../../sites/web/src/rpc/events";

const at = (iso: string) => timestampFromDate(new Date(iso));

describe("times", () => {
  it("reads a Timestamp as the Date it names, and a missing one as an invalid Date", () => {
    expect(dateOf(at("2026-10-14T18:00:00Z")).toISOString()).toBe(
      "2026-10-14T18:00:00.000Z",
    );
    expect(Number.isNaN(dateOf(undefined).getTime())).toBe(true);
  });

  it("leaves a request's time unset for a missing or invalid Date, so Go answers and nothing throws", () => {
    expect(timestampOrUnset(null)).toBeUndefined();
    expect(timestampOrUnset(new Date(Number.NaN))).toBeUndefined();
    expect(timestampOrUnset(new Date("2026-10-14T18:00:00Z"))?.seconds).toBe(
      1_792_000_800n,
    );
  });
});

describe("what an officer's form sends", () => {
  it("turns the form's Date, null and words into a request", () => {
    const request = eventFields({
      title: "GBM",
      startsAt: new Date("2026-10-14T18:00:00Z"),
      pointsValue: 10,
      location: undefined,
      description: "Pizza",
      maxCheckIns: null,
    });
    expect(request.startsAt?.seconds).toBe(1_792_000_800n);
    expect(request.maxCheckIns).toBeUndefined();
    expect(request.location).toBeUndefined();
    expect(request.description).toBe("Pizza");
    expect(
      eventFields({ ...request, startsAt: new Date(), maxCheckIns: 40 })
        .maxCheckIns,
    ).toBe(40);
  });

  it("names the series' cadence and the edit's reach as Go's enums", () => {
    expect(cadenceEnum("weekly")).toBe(EventCadence.WEEKLY);
    expect(cadenceEnum("biweekly")).toBe(EventCadence.BIWEEKLY);
    expect(scopeEnum("one")).toBe(EventScope.ONE);
    expect(scopeEnum("future")).toBe(EventScope.FUTURE);
  });
});

describe("a door that cannot fill", () => {
  const answer = (
    event: Partial<{
      archivedAt: ReturnType<typeof at>;
      checkInEnabled: boolean;
    }>,
    more: { isPast?: boolean; notYetOpen?: boolean } = {},
  ) =>
    create(EventServiceGetByIdResponseSchema, {
      event: {
        id: "e1",
        title: "GBM",
        startsAt: at("2026-10-14T18:00:00Z"),
        checkInEnabled: true,
        ...event,
      },
      ...more,
    });

  it.each([
    ["archived", answer({ archivedAt: at("2026-10-10T18:00:00Z") })],
    ["switched off", answer({ checkInEnabled: false })],
    ["past", answer({}, { isPast: true })],
    ["an answer with no event", create(EventServiceGetByIdResponseSchema, {})],
  ])("is shut when the event is %s", (_name, shut) => {
    expect(doorIsShut(shut)).toBe(true);
  });

  it("is not shut while the door is open, or open later", () => {
    expect(doorIsShut(answer({}))).toBe(false);
    expect(doorIsShut(answer({}, { notYetOpen: true }))).toBe(false);
  });
});

describe("an event as the screens read it", () => {
  it("gives the officer's detail Dates, nulls and the words the tRPC procedure used", () => {
    const answer = create(EventServiceGetByIdResponseSchema, {
      event: {
        id: "e1",
        title: "GBM",
        startsAt: at("2026-10-14T18:00:00Z"),
        pointsValue: 10,
        checkInEnabled: true,
        currentCheckIns: 1,
      },
      series: { seriesId: "s", cadence: EventCadence.BIWEEKLY, position: 2 },
      roster: [
        {
          userId: "u1",
          email: "a@gatech.edu",
          method: EventCheckInMethod.MANUAL,
          pointsEarned: 10,
          checkedInAt: at("2026-10-14T18:05:00Z"),
        },
      ],
      rosterTotal: 1,
      opensAt: at("2026-10-14T16:00:00Z"),
    });
    const detail = eventDetail(answer);
    expect(detail.event.archivedAt).toBeNull();
    expect(detail.event.maxCheckIns).toBeNull();
    expect(detail.event.location).toBeNull();
    expect(detail.series?.cadence).toBe("biweekly");
    expect(detail.roster[0]).toMatchObject({
      name: null,
      method: "manual",
    });
    expect(detail.roster[0]?.checkedInAt.toISOString()).toBe(
      "2026-10-14T18:05:00.000Z",
    );
    expect(detail.opensAt.toISOString()).toBe("2026-10-14T16:00:00.000Z");
  });

  it("refuses an answer with no event rather than showing an empty one", () => {
    expect(() =>
      eventDetail(create(EventServiceGetByIdResponseSchema, {})),
    ).toThrow("no event");
  });

  it("gives the member's list a null for a place in line or a seat count that is unset", () => {
    const [event] = upcomingEvents(
      create(EventServiceUpcomingResponseSchema, {
        events: [
          {
            id: "e1",
            title: "GBM",
            startsAt: at("2026-10-14T18:00:00Z"),
            rsvpedAt: at("2026-10-01T18:00:00Z"),
            rsvpOpen: true,
          },
        ],
      }),
    );
    expect(event).toMatchObject({
      attendedAt: null,
      seatsLeft: null,
      waitlistPosition: null,
      full: false,
      rsvpOpen: true,
    });
    expect(event?.rsvpedAt?.toISOString()).toBe("2026-10-01T18:00:00.000Z");
  });

  it("is null for a code that admits to nothing", () => {
    expect(peekedEvent({})).toBeNull();
    expect(
      peekedEvent({
        event: {
          $typeName: "buzz.v1.EventPeek",
          title: "GBM",
          startsAt: at("2026-10-14T18:00:00Z"),
          pointsValue: 5,
          checkInOpen: false,
        },
      }),
    ).toMatchObject({ title: "GBM", location: null, checkInOpen: false });
  });
});

describe("elections", () => {
  it("reads a member's elections with Dates, phase words and a null for an unset count", () => {
    const answer = create(ElectionServiceCurrentResponseSchema, {
      year: "2026-2027",
      checkIns: 3,
      elections: [
        {
          id: "el1",
          title: "Board",
          phase: ElectionPhase.VOTING,
          closesAt: at("2026-11-05T18:00:00Z"),
          minCheckIns: 2,
          positions: [
            {
              id: "p1",
              title: "President",
              candidates: [{ id: "c1", name: "Ada", statement: "Hi" }],
              mine: {
                id: "c1",
                status: CandidateStatus.PENDING,
                statement: "Hi",
              },
            },
            { id: "p2", title: "Treasurer" },
          ],
        },
      ],
    });
    const [election] = currentElections(answer).elections;
    expect(election).toMatchObject({ phase: "voting", opensAt: null });
    expect(election?.closesAt?.toISOString()).toBe("2026-11-05T18:00:00.000Z");
    expect(election?.positions[0]?.candidates[0]?.votes).toBeNull();
    expect(election?.positions[0]?.mine?.status).toBe("pending");
    expect(election?.positions[1]?.mine).toBeNull();
  });

  it("reads an officer's elections with a null for what Go leaves unset", () => {
    const [election] = adminElections(
      create(ElectionServiceListResponseSchema, {
        elections: [
          {
            id: "el1",
            year: "2026-2027",
            title: "Board",
            phase: ElectionPhase.NOMINATING,
            minCheckIns: 1,
            positions: [
              {
                id: "p1",
                title: "President",
                candidates: [
                  {
                    id: "c1",
                    email: "a@gatech.edu",
                    status: CandidateStatus.APPROVED,
                  },
                ],
              },
            ],
          },
        ],
      }),
    );
    expect(election).toMatchObject({
      phase: "nominating",
      opensAt: null,
      rollSize: null,
      stuck: null,
    });
    expect(election?.positions[0]?.candidates[0]).toMatchObject({
      name: null,
      votes: null,
      status: "approved",
    });
  });

  it("sends a time, or the switch that clears it, never both", () => {
    const when = new Date("2026-11-05T18:00:00Z");
    expect(opensAtField(when)).toEqual({ opensAt: timestampFromDate(when) });
    expect(opensAtField(null)).toEqual({ clearOpensAt: true });
    expect(closesAtField(when)).toEqual({ closesAt: timestampFromDate(when) });
    expect(closesAtField(null)).toEqual({ clearClosesAt: true });
  });

  it("names a phase as Go's enum", () => {
    expect(phaseEnum("published")).toBe(ElectionPhase.PUBLISHED);
  });

  it("gives the tally's rows to the CSV as text and numbers", () => {
    const row = (...cells: (string | number)[]) =>
      create(ListValueSchema, {
        values: cells.map((cell) =>
          typeof cell === "number"
            ? { kind: { case: "numberValue" as const, value: cell } }
            : { kind: { case: "stringValue" as const, value: cell } },
        ),
      });
    expect(tallyRows([row("Position", "Votes"), row("President", 12)])).toEqual(
      [
        ["Position", "Votes"],
        ["President", 12],
      ],
    );
  });
});
