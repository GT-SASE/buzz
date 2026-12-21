import { timestampDate, timestampFromDate } from "@bufbuild/protobuf/wkt";
import { cleanup, fireEvent, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, mock } from "bun:test";

import { AUDIT_ACTIONS } from "~/app/portal/(member)/admin/audit/actions";
import {
  AuditService,
  type AuditServiceLedgerRequest,
  type AuditServiceLogRequest,
} from "../../packages/contract/src/gen/buzz/v1/audit_pb";
import { holdTimers } from "../helpers/held-timer";
import { renderWithRpc } from "../helpers/rpc";

/** How many ledger rows Go says match: two is one page, more is paged. */
let ledgerTotal = 2;

/** What each list was last asked for. */
const asked: {
  log: AuditServiceLogRequest[];
  ledger: AuditServiceLedgerRequest[];
} = { log: [], ledger: [] };

const NOW = new Date("2026-11-20T15:30:00.000Z");

const logAnswer = {
  total: 2,
  rows: [
    {
      id: "a1",
      at: timestampFromDate(NOW),
      action: "member.set_role",
      actorId: "boss",
      actorName: "Bea Boss",
      actorEmail: "bea@gatech.edu",
      targetType: "member",
      targetId: "m1",
      targetLabel: "ada@gatech.edu",
      targetName: "Ada Lovelace",
      targetEmail: "ada@gatech.edu",
      before: { role: "MEMBER" },
      after: { role: "ADMIN" },
    },
    {
      id: "a2",
      at: timestampFromDate(NOW),
      action: "export.roster",
      actorId: "off",
      actorEmail: "off@gatech.edu",
      targetType: "roster",
      after: { rows: 40, truncated: false, search: "" },
    },
  ],
};

const ledgerAnswer = {
  total: 2,
  net: 6,
  rows: [
    {
      id: "l1",
      at: timestampFromDate(NOW),
      delta: 10,
      reason: "Checked in: GBM 3",
      source: "check_in",
      eventId: "e1",
      userId: "m1",
      name: "Ada Lovelace",
      email: "ada@gatech.edu",
    },
    {
      id: "l2",
      at: timestampFromDate(NOW),
      delta: -4,
      reason: "Check-in removed: Workshop",
      source: "check_in_removed",
      eventId: "e2",
      userId: "m2",
      email: "bo@gatech.edu",
      actorName: "Bea Boss",
      actorEmail: "bea@gatech.edu",
    },
  ],
};

// portal-ui reaches the sign-out server action, which needs next-auth and a
// Next runtime; the empty state is all this view takes from it.
mock.module("~/app/portal/_components/portal-ui", () => ({
  EmptyState: ({
    title,
    children,
  }: {
    title: string;
    children?: React.ReactNode;
  }) => (
    <div>
      <p>{title}</p>
      {children}
    </div>
  ),
}));

// Dynamic, after the mocks: a static import would load the real modules first.
const { AuditView } =
  await import("../../sites/web/src/app/portal/(member)/admin/audit/audit-view");

/** Go answers the two lists and the officers who appear in the log. */
function renderAudit() {
  return renderWithRpc(<AuditView />, (router) => {
    router.service(AuditService, {
      log: (request) => {
        asked.log.push(request);
        return logAnswer;
      },
      ledger: (request) => {
        asked.ledger.push(request);
        // A search nobody matches, so the empty state offers the clear button.
        if (request.search === "zzz") return { total: 0, net: 0, rows: [] };
        return { ...ledgerAnswer, total: ledgerTotal };
      },
      actors: () => ({
        actors: [
          { id: "boss", name: "Bea Boss", email: "bea@gatech.edu" },
          { id: "off", email: "off@gatech.edu" },
        ],
      }),
    });
  });
}

afterEach(() => {
  cleanup();
  asked.log = [];
  asked.ledger = [];
  ledgerTotal = 2;
});

const last = <T,>(list: T[]) => list[list.length - 1]!;

describe("AuditView audit log", () => {
  it("lists what each officer did, to whom, and what changed", async () => {
    renderAudit();

    // Both layouts are in the DOM; CSS decides which one is seen.
    expect(
      (await screen.findAllByText("Changed a role")).length,
    ).toBeGreaterThan(0);
    expect(screen.getAllByText("Ada Lovelace").length).toBeGreaterThan(0);
    expect(screen.getAllByText("Member to Officer").length).toBeGreaterThan(0);
    expect(screen.getAllByText("Whole roster").length).toBeGreaterThan(0);
    expect(screen.getAllByText("40 rows").length).toBeGreaterThan(0);
    expect(screen.getByText("Showing 1-2 of 2")).toBeTruthy();
    expect(screen.getByRole("table", { name: "Audit log" })).toBeTruthy();
  });

  it("names an account that is gone, and reads an export that has no before", async () => {
    renderAudit();

    await screen.findAllByText("Exported the roster");
    // The second row has no actor name, so the email stands in for it.
    expect(screen.getAllByText("off@gatech.edu").length).toBeGreaterThan(0);
  });

  it("starts on the first page with no filter", async () => {
    renderAudit();
    await screen.findAllByText("Changed a role");

    expect(last(asked.log)).toMatchObject({
      limit: 25,
      offset: 0,
    });
    expect(last(asked.log).actorId).toBeUndefined();
    expect(last(asked.log).action).toBeUndefined();
    expect(last(asked.log).from).toBeUndefined();
    expect(last(asked.log).to).toBeUndefined();
  });

  it("filters by officer, action and day, in Atlanta time", async () => {
    renderAudit();
    await screen.findAllByText("Changed a role");

    fireEvent.change(screen.getByLabelText("Officer"), {
      target: { value: "boss" },
    });
    fireEvent.change(screen.getByLabelText("Action"), {
      target: { value: "member.set_role" },
    });
    fireEvent.change(screen.getByLabelText("From"), {
      target: { value: "2026-11-20" },
    });
    fireEvent.change(screen.getByLabelText("To"), {
      target: { value: "2026-11-20" },
    });

    await waitFor(() => expect(last(asked.log).to).toBeDefined());
    const input = last(asked.log);
    expect(input).toMatchObject({
      actorId: "boss",
      action: "member.set_role",
      offset: 0,
    });
    expect(timestampDate(input.from!).toISOString()).toBe(
      "2026-11-20T05:00:00.000Z",
    );
    expect(timestampDate(input.to!).toISOString()).toBe(
      "2026-11-21T05:00:00.000Z",
    );
  });

  it("offers every officer in the log and every action", async () => {
    renderAudit();

    const officers = (await screen.findByLabelText(
      "Officer",
    )) as HTMLSelectElement;
    await screen.findAllByText("Changed a role");
    expect([...officers.options].map((option) => option.textContent)).toEqual([
      "Everyone",
      "Bea Boss",
      "off@gatech.edu",
    ]);
    const actions = screen.getByLabelText("Action") as HTMLSelectElement;
    // "Any action" plus every audited action, so a new one cannot slip by unlabeled.
    expect(actions.options.length).toBe(1 + AUDIT_ACTIONS.length);
  });
});

describe("AuditView points ledger", () => {
  it("lists signed points with the reason and where they came from", async () => {
    renderAudit();
    fireEvent.click(
      await screen.findByRole("button", { name: "Points ledger" }),
    );

    expect((await screen.findAllByText("+10")).length).toBeGreaterThan(0);
    expect(screen.getAllByText("-4").length).toBeGreaterThan(0);
    expect(screen.getAllByText("Checked in: GBM 3").length).toBeGreaterThan(0);
    expect(screen.getAllByText("bo@gatech.edu").length).toBeGreaterThan(0);
    expect(
      screen.getAllByText("Check-in removed, by Bea Boss").length,
    ).toBeGreaterThan(0);
    expect(screen.getByText(/Net \+6 points across all of them/)).toBeTruthy();
    expect(screen.getByRole("table", { name: "Points ledger" })).toBeTruthy();
  });

  it("filters by member and source", async () => {
    renderAudit();
    fireEvent.click(
      await screen.findByRole("button", { name: "Points ledger" }),
    );
    await screen.findAllByText("+10");

    fireEvent.change(screen.getByLabelText("Source"), {
      target: { value: "kin_award" },
    });
    await waitFor(() =>
      expect(last(asked.ledger)).toMatchObject({
        source: "kin_award",
        offset: 0,
      }),
    );

    fireEvent.change(screen.getByLabelText("Member"), {
      target: { value: "  ada " },
    });
    // The search waits for a pause in typing, then sends it trimmed.
    await waitFor(() =>
      expect(last(asked.ledger)).toMatchObject({
        search: "ada",
        source: "kin_award",
        offset: 0,
      }),
    );
  });

  /** Longer than the search debounce, so anything it would send has been sent. */
  const pause = () => new Promise((resolve) => setTimeout(resolve, 450));

  it("sends one search after typing stops, not one per keystroke", async () => {
    renderAudit();
    fireEvent.click(
      await screen.findByRole("button", { name: "Points ledger" }),
    );
    await screen.findAllByText("+10");

    fireEvent.change(screen.getByLabelText("Member"), {
      target: { value: "a" },
    });
    fireEvent.change(screen.getByLabelText("Member"), {
      target: { value: "ad" },
    });
    fireEvent.change(screen.getByLabelText("Member"), {
      target: { value: "ada" },
    });
    await waitFor(() => expect(last(asked.ledger).search).toBe("ada"));
    await pause();

    expect(asked.ledger.map((request) => request.search)).toEqual([
      undefined,
      "ada",
    ]);
  });

  it("asks nothing new when a typed character is deleted again", async () => {
    renderAudit();
    fireEvent.click(
      await screen.findByRole("button", { name: "Points ledger" }),
    );
    await screen.findAllByText("+10");
    const before = asked.ledger.length;

    fireEvent.change(screen.getByLabelText("Member"), {
      target: { value: "x" },
    });
    fireEvent.change(screen.getByLabelText("Member"), {
      target: { value: "" },
    });
    await pause();

    expect(asked.ledger).toHaveLength(before);
  });

  it("follows the box when a keystroke lands before the last search has rendered", async () => {
    ledgerTotal = 60;
    const timers = holdTimers(250);
    try {
      renderAudit();
      fireEvent.click(
        await screen.findByRole("button", { name: "Points ledger" }),
      );
      await screen.findAllByText("+10");

      // "ada" settles and is sent, and the box is emptied before React has
      // committed that: the keystroke runs against the render that still has
      // no search.
      fireEvent.change(screen.getByLabelText("Member"), {
        target: { value: "ada" },
      });
      timers.fire();
      fireEvent.change(screen.getByLabelText("Member"), {
        target: { value: "" },
      });
      await waitFor(() =>
        expect(last(asked.ledger)).toMatchObject({ search: "ada", offset: 0 }),
      );
      await screen.findByText(/^Showing 1-2 of 60/);

      fireEvent.click(screen.getByRole("button", { name: "Next" }));
      await screen.findByText(/^Showing 26-27 of 60/);

      // The box says nothing, so the ledger must stop searching "ada" and go
      // back to the first page.
      timers.fire();
      await waitFor(() => expect(last(asked.ledger).search ?? "").toBe(""));
      expect(last(asked.ledger)).toMatchObject({ offset: 0 });
      expect((screen.getByLabelText("Member") as HTMLInputElement).value).toBe(
        "",
      );
      expect(await screen.findByText(/^Showing 1-2 of 60/)).toBeTruthy();
    } finally {
      timers.release();
    }
  });

  it("drops a search still waiting when the filters are cleared", async () => {
    renderAudit();
    fireEvent.click(
      await screen.findByRole("button", { name: "Points ledger" }),
    );
    await screen.findAllByText("+10");

    fireEvent.change(screen.getByLabelText("Member"), {
      target: { value: "zzz" },
    });
    await screen.findByText("No points match.");

    // A new search, then the clear before its pause is up.
    fireEvent.change(screen.getByLabelText("Member"), {
      target: { value: "ada" },
    });
    fireEvent.click(screen.getByText("Clear the filters"));
    await pause();

    expect(asked.ledger.map((request) => request.search)).not.toContain("ada");
    expect((screen.getByLabelText("Member") as HTMLInputElement).value).toBe(
      "",
    );
    expect((await screen.findAllByText("+10")).length).toBeGreaterThan(0);
  });

  it("offers the way back beside the filters while rows still match", async () => {
    renderAudit();
    fireEvent.click(
      await screen.findByRole("button", { name: "Points ledger" }),
    );
    await screen.findAllByText("+10");

    // Nothing is filtered, so the button is there but held.
    const clear = screen.getByRole("button", { name: "Clear filters" });
    expect(clear.getAttribute("aria-disabled")).toBe("true");
    fireEvent.click(clear);
    await pause();
    expect(asked.ledger).toHaveLength(1);

    fireEvent.change(screen.getByLabelText("From"), {
      target: { value: "2026-11-01" },
    });
    await waitFor(() => expect(last(asked.ledger).from).toBeDefined());
    expect(clear.getAttribute("aria-disabled")).toBeNull();
    // Rows are still listed: this is not the empty state's button.
    expect((await screen.findAllByText("+10")).length).toBeGreaterThan(0);

    fireEvent.click(clear);
    await waitFor(() => expect(last(asked.ledger).from).toBeUndefined());
    expect((screen.getByLabelText("From") as HTMLInputElement).value).toBe("");
    expect(clear.getAttribute("aria-disabled")).toBe("true");
    // Still the button the keyboard was on.
    expect(screen.getByRole("button", { name: "Clear filters" })).toBe(clear);
  });
});
