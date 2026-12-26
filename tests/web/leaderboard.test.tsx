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

  it("names the tier beside all-time points", () => {
    render(<Leaderboard data={data} tiered />);

    expect(screen.getByText("Regular, 4 events")).toBeTruthy();
  });
});
