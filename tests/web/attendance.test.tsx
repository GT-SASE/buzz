import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import {
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  mock,
  vi,
} from "bun:test";

import { ChapterService } from "../../packages/contract/src/gen/buzz/v1/chapter_pb";
import { rpcWrapper } from "../helpers/event-rpc";

const asked = vi.fn((period?: string) => void period);

mock.module("next/link", () => ({
  default: ({
    href,
    children,
    ...props
  }: {
    href: string;
    children: ReactNode;
  }) => (
    <a href={href} {...props}>
      {children}
    </a>
  ),
}));

const at = (iso: string) => timestampFromDate(new Date(iso));

import { Attendance } from "../../sites/web/src/app/portal/(member)/admin/attendance";

let wrapper: ReturnType<typeof rpcWrapper>["wrapper"];
beforeEach(() => {
  asked.mockClear();
  ({ wrapper } = rpcWrapper(({ service }) => {
    service(ChapterService, {
      attendance: (request) => {
        asked(request.period);
        return {
          period: request.period ?? "semester",
          since: at("2025-08-01T04:00:00.000Z"),
          until: at("2026-04-01T15:00:00.000Z"),
          events: 2,
          checkIns: 69,
          uniqueMembers: 40,
          averageAttendance: 34.5,
          series: [
            {
              id: "event-12",
              title: "March GBM",
              startsAt: at("2026-03-12T22:30:00.000Z"),
              checkIns: 41,
            },
            {
              id: "event-8",
              title: "Spring Kickoff",
              startsAt: at("2026-01-16T23:00:00.000Z"),
              checkIns: 28,
            },
          ],
        };
      },
      turnout: () => ({
        events: [
          {
            id: "event-8",
            title: "Spring Kickoff",
            startsAt: at("2026-01-16T23:00:00.000Z"),
            checkIns: 28,
            firstTimers: 20,
            returning: 8,
          },
          {
            id: "event-12",
            title: "March GBM",
            startsAt: at("2026-03-12T22:30:00.000Z"),
            checkIns: 41,
            firstTimers: 9,
            returning: 32,
          },
        ],
        upcoming: [
          {
            id: "event-14",
            title: "April GBM",
            startsAt: at("2026-04-09T22:30:00.000Z"),
            rsvps: 17,
          },
        ],
      }),
    });
  }));
});

afterEach(cleanup);

describe("Attendance", () => {
  it("lists each event with a link to its officer page", async () => {
    render(<Attendance />, { wrapper });

    expect(
      screen.getByRole("heading", { name: "Attendance over time" }),
    ).toBeTruthy();
    await waitFor(() =>
      expect(document.body.textContent).toContain(
        "69 check-ins from 40 members across 2 events, about 34.5 per event.",
      ),
    );

    const kickoff = await screen.findByRole("link", {
      name: /Spring Kickoff/i,
    });
    expect(kickoff.getAttribute("href")).toBe("/portal/admin/events/event-8");
  });

  it("shows first-timers and returning members per event, and upcoming RSVPs", async () => {
    render(<Attendance />, { wrapper });

    expect(
      await screen.findByRole("heading", { name: "Check-ins per event" }),
    ).toBeTruthy();
    const row = screen.getByRole("row", { name: /March GBM/ });
    expect(row.textContent).toContain("32");
    expect(row.textContent).toContain("9");
    expect(
      screen.getByRole("link", { name: /April GBM/ }).textContent,
    ).toContain("17");
  });

  it("asks for a different window when an officer picks a period", async () => {
    const user = userEvent.setup();
    render(<Attendance />, { wrapper });

    expect(
      screen
        .getByRole("radio", { name: "School year" })
        .getAttribute("aria-checked"),
    ).toBe("true");
    await waitFor(() => expect(asked).toHaveBeenCalledWith("semester"));

    await user.click(screen.getByRole("radio", { name: "Last 30 days" }));
    await waitFor(() => expect(asked).toHaveBeenCalledWith("30d"));
  });
});
