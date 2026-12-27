import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "bun:test";

import { Leaderboard } from "../../sites/web/src/app/portal/_components/leaderboard";

afterEach(cleanup);

const data = {
  top: [
    {
      rank: 1,
      name: "Ada",
      anonymous: false,
      totalPoints: 40,
      totalEvents: 4,
      isYou: false,
    },
  ],
  you: null,
};

describe("Leaderboard", () => {
  // A tier is earned on all-time points, so a semester's total names none.
  it("names no tier for a semester or a school year", () => {
    render(<Leaderboard data={data} />);

    expect(screen.getByText("4 events")).toBeTruthy();
  });

  it("leaves nobody from the last period behind when tied ranks change", () => {
    const board = (...rows: [rank: number, name: string][]) => ({
      top: rows.map(([rank, name]) => ({ ...data.top[0]!, rank, name })),
      you: null,
    });
    const { rerender } = render(
      <Leaderboard
        data={board([1, "Ada"], [1, "Ben"], [1, "Cal"], [4, "Dee"])}
      />,
    );
    rerender(
      <Leaderboard
        data={board([1, "Eve"], [2, "Fay"], [3, "Gus"], [4, "Hal"])}
      />,
    );

    expect(screen.getAllByRole("listitem")).toHaveLength(4);
    expect(screen.queryByText("Ben")).toBeNull();
  });

  it("names the tier beside all-time points", () => {
    render(<Leaderboard data={data} tiered />);

    expect(screen.getByText("Regular, 4 events")).toBeTruthy();
  });
});
